package nova_test

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud"
	"github.com/gophercloud/gophercloud/openstack/compute/v2/extensions/usage"
	"github.com/gophercloud/gophercloud/pagination"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contract "github.com/cobaltcore-dev/lightstack/test/contract"
)

// TestNovaListTenantUsage_Contract tests GET /v2.1/:project_id/os-simple-tenant-usage
func TestNovaListTenantUsage_Contract(t *testing.T) {
	skipIfLightstackNotRunning(t)

	client := setupNovaClient(t)

	// Query parameters for date range
	// Upstream's window format: an RFC 3339 value with Z or an offset is refused (SPEC-035 FR-010).
	start := time.Now().UTC().Add(-24 * time.Hour).Format(usageLayout)
	end := time.Now().UTC().Format(usageLayout)

	url := client.ServiceURL("os-simple-tenant-usage") + "?start=" + start + "&end=" + end
	req, err := http.NewRequest("GET", url, nil)
	require.NoError(t, err)

	req.Header.Set("X-Auth-Token", client.TokenID)

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)

	respBody, _ := io.ReadAll(resp.Body)
	var result struct {
		TenantUsages []map[string]interface{} `json:"tenant_usages"`
	}
	err = json.Unmarshal(respBody, &result)
	require.NoError(t, err)

	assert.NotNil(t, result.TenantUsages)
}

// TestNovaGetTenantUsage_Contract tests GET /v2.1/:project_id/os-simple-tenant-usage/:tenant_id
func TestNovaGetTenantUsage_Contract(t *testing.T) {
	skipIfLightstackNotRunning(t)

	client := setupNovaClient(t)

	// Get project ID from token
	projectID := contract.GetProjectIDFromToken(t, client)
	// A project with no instance in the window answers {} (SPEC-035 FR-018); this one has one.
	createServer(t, client.TokenID, "usage-show", "")

	// Upstream's window format: an RFC 3339 value with Z or an offset is refused (SPEC-035 FR-010).
	// The end lies ahead; the server lowers it to the time of the request.
	start := time.Now().UTC().Add(-24 * time.Hour).Format(usageLayout)
	end := time.Now().UTC().Add(time.Hour).Format(usageLayout)

	url := client.ServiceURL("os-simple-tenant-usage", projectID) + "?start=" + start + "&end=" + end
	req, err := http.NewRequest("GET", url, nil)
	require.NoError(t, err)

	req.Header.Set("X-Auth-Token", client.TokenID)

	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)

	respBody, _ := io.ReadAll(resp.Body)
	var result struct {
		TenantUsage map[string]interface{} `json:"tenant_usage"`
	}
	err = json.Unmarshal(respBody, &result)
	require.NoError(t, err)

	assert.NotEmpty(t, result.TenantUsage)
	assert.Equal(t, projectID, result.TenantUsage["tenant_id"])
}

// usageLinkPage is one page of a usage report, driven by gophercloud's pager through the report's
// own next links (tenant_usage_links / tenant_usages_links). It reads nothing but the instance
// ids, so the paging contract is checked on its own (SPEC-035 US2).
type usageLinkPage struct {
	pagination.LinkedPageBase
	linksKey string
}

func (p usageLinkPage) NextPageURL() (string, error) {
	body, _ := p.Body.(map[string]any)
	raw, err := json.Marshal(body[p.linksKey])
	if err != nil {
		return "", err
	}
	var links []gophercloud.Link
	if string(raw) != "null" {
		if err := json.Unmarshal(raw, &links); err != nil {
			return "", err
		}
	}
	return gophercloud.ExtractNextURL(links)
}

// IsEmpty is false: the pager ends on a page without a next link.
func (p usageLinkPage) IsEmpty() (bool, error) { return false, nil }

// instanceIDs returns the instance ids of one page, of show or index alike.
func (p usageLinkPage) instanceIDs() []string {
	var entries []any
	body, _ := p.Body.(map[string]any)
	if one, ok := body["tenant_usage"].(map[string]any); ok {
		entries = append(entries, one)
	}
	if many, ok := body["tenant_usages"].([]any); ok {
		entries = append(entries, many...)
	}
	var ids []string
	for _, e := range entries {
		usages, _ := e.(map[string]any)["server_usages"].([]any)
		for _, u := range usages {
			ids = append(ids, u.(map[string]any)["instance_id"].(string))
		}
	}
	return ids
}

// pageUsage follows a usage report from url with gophercloud's pager and counts how often each
// instance appears; it fails if a page holds more than one instance, since every walk asks for
// limit=1.
func pageUsage(t *testing.T, client *gophercloud.ServiceClient, url, linksKey string) map[string]int {
	t.Helper()
	seen := map[string]int{}
	pager := pagination.NewPager(client, url, func(r pagination.PageResult) pagination.Page {
		return usageLinkPage{LinkedPageBase: pagination.LinkedPageBase{PageResult: r}, linksKey: linksKey}
	})
	pages := 0
	err := pager.EachPage(func(page pagination.Page) (bool, error) {
		pages++
		ids := page.(usageLinkPage).instanceIDs()
		if len(ids) > 1 {
			t.Errorf("page %d of %s holds %d instances; want at most limit=1", pages, url, len(ids))
			return false, nil
		}
		for _, id := range ids {
			seen[id]++
		}
		return pages < 10000, nil
	})
	require.NoError(t, err)
	return seen
}

// usageLayout is upstream's first window format.
const usageLayout = "2006-01-02T15:04:05"

// usageQuery is a window around now in upstream's first format, plus limit=1.
func usageQuery() string {
	now := time.Now().UTC()
	return "?start=" + now.Add(-time.Hour).Format(usageLayout) + "&end=" + now.Add(time.Hour).Format(usageLayout) + "&limit=1"
}

// TestNovaTenantUsagePaging_Contract pages one project's report and the every-project report at
// microversion 2.40 with limit=1 through gophercloud's pager (SPEC-035 US2, contract C2/C3): every
// page holds at most one instance, and each server this test created appears exactly once.
func TestNovaTenantUsagePaging_Contract(t *testing.T) {
	skipIfLightstackNotRunning(t)

	client := setupNovaClient(t)
	client.Microversion = "2.40"
	projectID := contract.GetProjectIDFromToken(t, client)
	a := createServer(t, client.TokenID, "usage-page-a", "")
	b := createServer(t, client.TokenID, "usage-page-b", "")

	for _, walk := range []struct{ name, url, linksKey string }{
		{"show", client.ServiceURL("os-simple-tenant-usage", projectID) + usageQuery(), "tenant_usage_links"},
		{"index", client.ServiceURL("os-simple-tenant-usage") + usageQuery() + "&detailed=1", "tenant_usages_links"},
	} {
		t.Run(walk.name, func(t *testing.T) {
			seen := pageUsage(t, client, walk.url, walk.linksKey)
			assert.Equal(t, 1, seen[a], "server %s appears %d times; want once", a, seen[a])
			assert.Equal(t, 1, seen[b], "server %s appears %d times; want once", b, seen[b])
		})
	}
}

// TestNovaTenantUsageWindow_Contract reads one project's report through gophercloud's typed usage
// client (SPEC-035 US3, contract C1/C4): a window sent with Z is refused, and a server created and
// deleted inside the window is reported as terminated, with its flavor's name and resource-hours
// that are its figures times its hours.
func TestNovaTenantUsageWindow_Contract(t *testing.T) {
	skipIfLightstackNotRunning(t)

	client := setupNovaClient(t)
	client.Microversion = "2.40"
	projectID := contract.GetProjectIDFromToken(t, client)

	t.Run("a window with Z is refused", func(t *testing.T) {
		url := client.ServiceURL("os-simple-tenant-usage", projectID) + "?start=" + time.Now().UTC().Format(time.RFC3339)
		_, err := client.Get(url, nil, &gophercloud.RequestOpts{OkCodes: []int{http.StatusBadRequest}})
		require.NoError(t, err, "GET %s; want 400", url)
	})

	t.Run("a deleted server is reported, terminated", func(t *testing.T) {
		start := time.Now().UTC().Add(-time.Hour)
		id := createServer(t, client.TokenID, "usage-window", "")
		deleteServer(t, client.TokenID, id)
		end := time.Now().UTC().Add(time.Hour)

		var found *usage.ServerUsage
		err := usage.SingleTenant(client, projectID, usage.SingleTenantOpts{Start: &start, End: &end}).
			EachPage(func(page pagination.Page) (bool, error) {
				tu, err := usage.ExtractSingleTenant(page)
				if err != nil {
					return false, err
				}
				var vcpuHours float64
				for i, su := range tu.ServerUsages {
					vcpuHours += float64(su.VCPUs) * su.Hours
					if su.InstanceID == id {
						found = &tu.ServerUsages[i]
					}
				}
				assert.InDelta(t, vcpuHours, tu.TotalVCPUsUsage, 1e-6, "a page's total_vcpus_usage is the sum of its vcpus × hours")
				return true, nil
			})
		require.NoError(t, err)
		require.NotNil(t, found, "deleted server %s is not in the report", id)
		assert.Equal(t, "terminated", found.State)
		assert.NotEmpty(t, found.Flavor, "flavor is the flavor's name")
	})
}

package nova

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"testing"
	"time"

	"github.com/cobaltcore-dev/lightstack/internal/database/dbtest"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// Shared fixtures of the os-simple-tenant-usage tests (SPEC-035).

// usageFlavorTiny is the seeded m1.tiny: 1 vCPU, 512 MB, 1 GB.
const usageFlavorTiny = "00000000-0000-0000-0000-000000000010"

// usageLayout is upstream's first window format, the one every test sends.
const usageLayout = "2006-01-02T15:04:05"

func ptr[T any](v T) *T { return &v }

// usageBase is a whole hour three days back: windows built on it lie wholly in the past, so a
// report's hours do not depend on when the test runs.
func usageBase() time.Time { return time.Now().UTC().Truncate(time.Hour).Add(-72 * time.Hour) }

// usageWindow renders start and end as the report's query parameters.
func usageWindow(start, end time.Time) string {
	return "start=" + start.Format(usageLayout) + "&end=" + end.Format(usageLayout)
}

// usageProject creates a project of its own for one test and removes it, its instances and its
// deleted-instance records afterwards (the records have no foreign key to cascade by).
func usageProject(t *testing.T) string {
	t.Helper()
	project := uuid.NewString()
	createUsageProject(t, project)
	return project
}

// createUsageProject creates project and registers its removal with everything it holds, deleted-instance
// records included.
func createUsageProject(t *testing.T, project string) {
	t.Helper()
	createTestProject(t, project, "usage-"+project[len(project)-8:])
	t.Cleanup(func() { dbtest.DeleteProject(t, testPool, project) })
}

// usageProjects returns n fresh projects in ascending id order.
func usageProjects(t *testing.T, n int) []string {
	t.Helper()
	ps := make([]string, n)
	for i := range ps {
		ps[i] = usageProject(t)
	}
	sort.Strings(ps)
	return ps
}

// usageAdjacentProjects returns n fresh projects whose ids share a random 24-character prefix
// and differ only in a counter, so no other test's project sorts between them: an index walk
// over them follows markers of this test's instances only.
func usageAdjacentProjects(t *testing.T, n int) []string {
	t.Helper()
	prefix := uuid.NewString()[:24]
	ps := make([]string, n)
	for i := range ps {
		ps[i] = fmt.Sprintf("%s%012x", prefix, i+1)
		createUsageProject(t, ps[i])
	}
	return ps
}

// insertUsageInstance inserts a live instance and removes it after the test. A nil flavor leaves
// the instance without one; a nil launched leaves it never launched.
func insertUsageInstance(t *testing.T, project, name, status string, flavor *string, launched *time.Time) string {
	t.Helper()
	id := uuid.NewString()
	created := time.Now().UTC()
	if launched != nil {
		created = *launched
	}
	if _, err := testPool.Exec(t.Context(),
		`INSERT INTO instances (id, name, project_id, user_id, flavor_id, status, created_at, launched_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		id, name, project, seededUserID, flavor, status, created, launched); err != nil {
		t.Fatalf("insert instance %s: %v", name, err)
	}
	t.Cleanup(func() { _, _ = testPool.Exec(context.Background(), "DELETE FROM instances WHERE id = $1", id) })
	return id
}

// insertDeletedInstance inserts a deleted-instance record; tiny gives it m1.tiny's name and
// figures, otherwise it has no flavor.
func insertDeletedInstance(t *testing.T, project, name string, tiny bool, launched *time.Time, terminated time.Time) string {
	t.Helper()
	id := uuid.NewString()
	var flavor *string
	var vcpus, memMB, localGB *int
	if tiny {
		flavor, vcpus, memMB, localGB = ptr("m1.tiny"), ptr(1), ptr(512), ptr(1)
	}
	if _, err := testPool.Exec(t.Context(),
		`INSERT INTO deleted_instances (id, project_id, name, flavor_name, vcpus, memory_mb, local_gb, launched_at, terminated_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		id, project, name, flavor, vcpus, memMB, localGB, launched, terminated); err != nil {
		t.Fatalf("insert deleted instance %s: %v", name, err)
	}
	return id
}

// usageGet requests path at the given compute microversion and decodes the body.
func usageGet(t *testing.T, r *gin.Engine, path, version string, headers map[string]string) (int, map[string]any) {
	t.Helper()
	code, body := doReq(r, http.MethodGet, path, "", withHeader(headers, "OpenStack-API-Version", "compute "+version))
	var out map[string]any
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("GET %s: decode %q: %v", path, body, err)
	}
	return code, out
}

// usageLinkPath returns the path and query of a page's next link, or "" if it has none.
func usageLinkPath(t *testing.T, page map[string]any, linksKey string) string {
	t.Helper()
	links, ok := page[linksKey].([]any)
	if !ok || len(links) == 0 {
		return ""
	}
	link, _ := links[0].(map[string]any)
	if link["rel"] != "next" {
		t.Fatalf("%s[0].rel = %v; want next", linksKey, link["rel"])
	}
	u, err := url.Parse(link["href"].(string))
	if err != nil {
		t.Fatalf("%s[0].href %v: %v", linksKey, link["href"], err)
	}
	return u.RequestURI()
}

// followUsage requests first and follows each page's next link until a page has none. It stops
// after 10 000 requests, so a server that never advances fails the test instead of hanging it.
func followUsage(t *testing.T, r *gin.Engine, first, version, linksKey string, headers map[string]string) []map[string]any {
	t.Helper()
	var pages []map[string]any
	for path := first; path != ""; {
		if len(pages) == 10000 {
			t.Fatalf("paging from %s did not end after 10000 requests", first)
		}
		code, page := usageGet(t, r, path, version, headers)
		if code != http.StatusOK {
			t.Fatalf("GET %s: code=%d body=%v", path, code, page)
		}
		pages = append(pages, page)
		path = usageLinkPath(t, page, linksKey)
	}
	return pages
}

// serverIDs returns the instance ids of one report entry, in order.
func serverIDs(entry map[string]any) []string {
	var ids []string
	usages, _ := entry["server_usages"].([]any)
	for _, u := range usages {
		ids = append(ids, u.(map[string]any)["instance_id"].(string))
	}
	return ids
}

// usageEntryFor returns the index page's entry for project, or nil.
func usageEntryFor(page map[string]any, project string) map[string]any {
	entries, _ := page["tenant_usages"].([]any)
	for _, e := range entries {
		if m := e.(map[string]any); m["tenant_id"] == project {
			return m
		}
	}
	return nil
}

// showPageIDs returns the instance ids of one show page.
func showPageIDs(page map[string]any) []string {
	entry, _ := page["tenant_usage"].(map[string]any)
	return serverIDs(entry)
}

// entryTotals returns an entry's four totals; an empty entry ({}) totals zero.
func entryTotals(entry map[string]any) [4]float64 {
	var out [4]float64
	for i, k := range []string{"total_hours", "total_vcpus_usage", "total_memory_mb_usage", "total_local_gb_usage"} {
		out[i], _ = entry[k].(float64)
	}
	return out
}

// withHeader returns a copy of h with key set to value.
func withHeader(h map[string]string, key, value string) map[string]string {
	out := map[string]string{key: value}
	for k, v := range h {
		out[k] = v
	}
	return out
}

package nova

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestTenantUsageEmptyShow pins upstream's answer for a project with no instance in the window
// (SPEC-035 FR-018): an empty tenant_usage object, at every microversion.
func TestTenantUsageEmptyShow(t *testing.T) {
	requireDB(t)
	r := newNovaTestRouter()
	project := usageProject(t)
	base := usageBase()
	insertUsageInstance(t, project, "later", "ACTIVE", ptr(usageFlavorTiny), ptr(base.Add(20*time.Hour)))
	path := "/v2.1/os-simple-tenant-usage/" + project + "?" + usageWindow(base, base.Add(10*time.Hour))

	for _, v := range []string{"2.1", "2.90"} {
		code, body := doReq(r, http.MethodGet, path, "", map[string]string{
			"OpenStack-API-Version": "compute " + v,
			"X-Test-Project":        project, "X-Test-User": seededUserID, "X-Test-Roles": "admin",
		})
		if code != http.StatusOK || strings.TrimSpace(body) != `{"tenant_usage":{}}` {
			t.Errorf("at %s: code=%d body=%s; want 200 {\"tenant_usage\":{}}", v, code, body)
		}
	}
}

// TestTenantUsageDefaultWindow pins the window's defaults (SPEC-035 FR-010): without start and end
// both are the time of the request, which is not refused, and an instance running then is listed.
func TestTenantUsageDefaultWindow(t *testing.T) {
	requireDB(t)
	r := newNovaTestRouter()
	project := usageProject(t)
	id := insertUsageInstance(t, project, "running", "ACTIVE", ptr(usageFlavorTiny), ptr(usageBase()))

	code, one := usageGet(t, r, "/v2.1/os-simple-tenant-usage/"+project, "2.40", testAuthHdr(project, seededUserID))
	if code != http.StatusOK {
		t.Fatalf("no window: code=%d body=%v; want 200", code, one)
	}
	entry, _ := one["tenant_usage"].(map[string]any)
	if serverUsageByID(entry, id) == nil {
		t.Errorf("no window: the running instance %s is not listed; body %v", id, one)
	}
}

// TestTenantUsageStateMap pins each instance's state (SPEC-035 FR-016): upstream's VM state,
// derived from the server status by the reverse of upstream's state map; a status upstream derives
// from a task is active; a status outside the map comes back in lower case, never as active.
func TestTenantUsageStateMap(t *testing.T) {
	requireDB(t)
	r := newNovaTestRouter()
	project := usageProject(t)
	base := usageBase()
	want := map[string]string{
		"ACTIVE": "active", "BUILD": "building", "SHUTOFF": "stopped", "ERROR": "error",
		"PAUSED": "paused", "SUSPENDED": "suspended", "RESCUE": "rescued", "VERIFY_RESIZE": "resized",
		"SHELVED": "shelved", "SHELVED_OFFLOADED": "shelved_offloaded",
		"REBOOT": "active", "HARD_REBOOT": "active", "REBUILD": "active", "MIGRATING": "active",
		"NOT_A_STATUS": "not_a_status",
	}
	ids := map[string]string{}
	for status := range want {
		ids[insertUsageInstance(t, project, status, status, ptr(usageFlavorTiny), ptr(base))] = status
	}

	path := "/v2.1/os-simple-tenant-usage/" + project + "?" + usageWindow(base, base.Add(time.Hour))
	code, one := usageGet(t, r, path, "2.40", testAuthHdr(project, seededUserID))
	if code != http.StatusOK {
		t.Fatalf("code=%d body=%v", code, one)
	}
	entry, _ := one["tenant_usage"].(map[string]any)
	for id, status := range ids {
		u := serverUsageByID(entry, id)
		if u == nil || u["state"] != want[status] {
			t.Errorf("status %s: usage %v; want state %q", status, u, want[status])
		}
	}
}

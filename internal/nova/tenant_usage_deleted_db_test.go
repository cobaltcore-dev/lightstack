package nova

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// TestDeletedInstanceRecord pins what a server's deletion leaves for the usage reports (SPEC-035
// FR-017): exactly one record, written with the deletion, holding the instance's project, name,
// flavor and launch time and the time it ended; and the report then lists it as terminated.
func TestDeletedInstanceRecord(t *testing.T) {
	requireDB(t)
	r := newNovaTestRouter()
	project := usageProject(t)
	hdr := testAuthHdr(project, seededUserID)
	before := time.Now().UTC().Truncate(time.Second)
	id := createTestServer(t, r, project, `{"server":{"name":"usage-deleted","flavorRef":"m1.tiny"}}`)

	if code, body := doReq(r, http.MethodDelete, "/v2.1/servers/"+id, "", hdr); code != http.StatusNoContent {
		t.Fatalf("delete server: code=%d body=%s", code, body)
	}
	after := time.Now().UTC().Add(time.Second)

	var gotProject, name string
	var flavor *string
	var vcpus, memMB, localGB *int
	var launched *time.Time
	var terminated time.Time
	var n int
	if err := testPool.QueryRow(t.Context(), `SELECT count(*) FROM deleted_instances WHERE id = $1`, id).Scan(&n); err != nil || n != 1 {
		t.Fatalf("deleted_instances rows for %s = %d (%v); want exactly 1", id, n, err)
	}
	if err := testPool.QueryRow(t.Context(),
		`SELECT project_id, name, flavor_name, vcpus, memory_mb, local_gb, launched_at, terminated_at
		   FROM deleted_instances WHERE id = $1`, id).
		Scan(&gotProject, &name, &flavor, &vcpus, &memMB, &localGB, &launched, &terminated); err != nil {
		t.Fatalf("read record: %v", err)
	}
	if gotProject != project || name != "usage-deleted" || flavor == nil || *flavor != "m1.tiny" ||
		vcpus == nil || *vcpus != 1 || memMB == nil || *memMB != 512 || localGB == nil || *localGB != 1 {
		t.Errorf("record = %s %s %v %v/%v/%v; want %s usage-deleted m1.tiny 1/512/1",
			gotProject, name, flavor, vcpus, memMB, localGB, project)
	}
	if launched == nil || launched.Before(before) || launched.After(after) {
		t.Errorf("launched_at = %v; want the boot's, within [%v, %v]", launched, before, after)
	}
	if terminated.Before(before) || terminated.After(after) {
		t.Errorf("terminated_at = %v; want the deletion's, within [%v, %v]", terminated, before, after)
	}
	if instanceCount(t, "usage-deleted", project) != 0 {
		t.Error("the instance row survived its deletion")
	}

	window := usageWindow(before.Add(-time.Hour), after.Add(time.Hour))
	code, one := usageGet(t, r, "/v2.1/os-simple-tenant-usage/"+project+"?"+window, "2.40", hdr)
	entry, _ := one["tenant_usage"].(map[string]any)
	if u := serverUsageByID(entry, id); code != http.StatusOK || u == nil || u["state"] != "terminated" {
		t.Errorf("report over the run: code=%d usage=%v; want the instance, terminated", code, u)
	}
}

// TestDeletedInstanceOutlivesProject pins clarification Q8: a deleted-instance record has no
// foreign key to its project, so the project's deletion leaves it, and the every-project report
// keeps showing that usage.
func TestDeletedInstanceOutlivesProject(t *testing.T) {
	requireDB(t)
	r := newNovaTestRouter()
	project := usageProject(t)
	base := usageBase()
	id := insertDeletedInstance(t, project, "orphan", true, ptr(base.Add(time.Hour)), base.Add(2*time.Hour))
	if _, err := testPool.Exec(t.Context(), "DELETE FROM projects WHERE id = $1", project); err != nil {
		t.Fatalf("delete project: %v", err)
	}

	code, all := usageGet(t, r, "/v2.1/os-simple-tenant-usage?"+usageWindow(base, base.Add(10*time.Hour))+"&detailed=1",
		"2.40", testAuthHdr(seededProjectID, seededUserID))
	if code != http.StatusOK {
		t.Fatalf("index: code=%d body=%v", code, all)
	}
	if serverUsageByID(usageEntryFor(all, project), id) == nil {
		t.Errorf("the deleted project's usage vanished from the every-project report")
	}
}

// deletedInstanceExists reports whether a deleted-instance record with id exists.
func deletedInstanceExists(t *testing.T, id string) bool {
	t.Helper()
	var n int
	if err := testPool.QueryRow(context.Background(), `SELECT count(*) FROM deleted_instances WHERE id = $1`, id).Scan(&n); err != nil {
		t.Fatalf("count deleted instance: %v", err)
	}
	return n == 1
}

// TestDeletedProjectServer pins SPEC-035 FR-026 and FR-027 from the compute side: when a server's project
// is deleted, the server stays — its usage still in the every-project report — and an administrator
// deletes it through the compute API, which writes its deleted-instance record and removes its ports.
func TestDeletedProjectServer(t *testing.T) {
	requireDB(t)
	r, _, _ := newNovaWithNetwork(t)
	project := usageProject(t)
	networkID, _ := createTestNetwork(t, project)
	id := createTestServer(t, r, project, `{"server":{"name":"usage-orphan","flavorRef":"m1.tiny","networks":[{"uuid":"`+networkID+`"}]}}`)
	admin := testAuthHdr(seededProjectID, seededUserID)

	if _, err := testPool.Exec(t.Context(), "DELETE FROM projects WHERE id = $1", project); err != nil {
		t.Fatalf("delete the project as Keystone does: %v", err)
	}

	now := time.Now().UTC()
	code, all := usageGet(t, r, "/v2.1/os-simple-tenant-usage?"+usageWindow(now.Add(-time.Hour), now.Add(time.Hour))+"&detailed=1", "2.40", admin)
	if code != http.StatusOK || serverUsageByID(usageEntryFor(all, project), id) == nil {
		t.Fatalf("every-project report after the project's deletion: code=%d; want the server's usage in it; body %v", code, all)
	}
	// The project's own report too: upstream's show filters by the id and never looks the project up.
	code, one := usageGet(t, r, "/v2.1/os-simple-tenant-usage/"+project+"?"+usageWindow(now.Add(-time.Hour), now.Add(time.Hour)), "2.40", admin)
	if entry, _ := one["tenant_usage"].(map[string]any); code != http.StatusOK || serverUsageByID(entry, id) == nil {
		t.Errorf("the deleted project's own report: code=%d; want the server's usage in it; body %v", code, one)
	}

	if code, body := doReq(r, http.MethodDelete, "/v2.1/servers/"+id, "", admin); code != http.StatusNoContent {
		t.Fatalf("administrator deleting the server of a deleted project: code=%d body=%s; want 204", code, body)
	}
	if !deletedInstanceExists(t, id) {
		t.Error("deleting the server of a deleted project wrote no deleted-instance record")
	}
	var ports int
	if err := testPool.QueryRow(t.Context(), "SELECT count(*) FROM ports WHERE device_id = $1", id).Scan(&ports); err != nil || ports != 0 {
		t.Errorf("ports of the deleted server: %d (%v); want none", ports, err)
	}
}

// TestDeletedInstanceEndingAfterTheWindow covers a report over a past period: an instance deleted
// after the window ends counts up to the window's end, and is reported terminated at its real end.
func TestDeletedInstanceEndingAfterTheWindow(t *testing.T) {
	requireDB(t)
	r := newNovaTestRouter()
	project := usageProject(t)
	base := usageBase()
	terminated := base.Add(20 * time.Hour)
	id := insertDeletedInstance(t, project, "outlived", true, ptr(base.Add(4*time.Hour)), terminated)

	code, one := usageGet(t, r, "/v2.1/os-simple-tenant-usage/"+project+"?"+usageWindow(base, base.Add(10*time.Hour)),
		"2.40", testAuthHdr(project, seededUserID))
	entry, _ := one["tenant_usage"].(map[string]any)
	u := serverUsageByID(entry, id)
	if code != http.StatusOK || u == nil {
		t.Fatalf("report: code=%d body=%v; want the deleted instance in it", code, one)
	}
	if u["hours"] != 6.0 || u["state"] != "terminated" || u["ended_at"] != terminated.Format(usageTimeLayout) {
		t.Errorf("usage = hours %v, state %v, ended_at %v; want 6, terminated, %s",
			u["hours"], u["state"], u["ended_at"], terminated.Format(usageTimeLayout))
	}
}

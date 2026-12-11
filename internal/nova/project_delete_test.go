package nova

import (
	"net/http"
	"strings"
	"testing"

	"github.com/cobaltcore-dev/lightstack/internal/database/dbtest"
	"github.com/google/uuid"
)

// TestDeletedProjectComputeIsDeletableByAdmin pins SPEC-035 FR-027 for compute: a deleted project's
// server group stays showable and deletable by an administrator by id, and its quotas through
// DELETE /os-quota-sets/{id}, as upstream's; a member of another project reaches neither.
func TestDeletedProjectComputeIsDeletableByAdmin(t *testing.T) {
	requireDB(t)
	ctx := t.Context()
	r := newNovaTestRouter()
	gone, group := uuid.NewString(), uuid.NewString()
	t.Cleanup(func() { dbtest.DeleteProject(t, testPool, gone) })
	if _, err := testPool.Exec(ctx, `INSERT INTO server_groups (id, name, policies, project_id) VALUES ($1, 'orphan', $2, $3)`,
		group, []string{"anti-affinity"}, gone); err != nil {
		t.Fatalf("server group: %v", err)
	}
	if _, err := testPool.Exec(ctx, `INSERT INTO quotas (project_id, resource, hard_limit) VALUES ($1, 'instances', 3)`, gone); err != nil {
		t.Fatalf("quota: %v", err)
	}
	member := map[string]string{"X-Test-Project": seededProjectID, "X-Test-User": seededUserID, "X-Test-Roles": "member"}
	admin := testAuthHdr(seededProjectID, seededUserID)
	count := func(query string) int {
		t.Helper()
		var n int
		if err := testPool.QueryRow(ctx, query, gone).Scan(&n); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return n
	}

	// An administrator finds it first, with all_projects, as upstream's; a member's all_projects is ignored.
	if code, body := doReq(r, http.MethodGet, "/v2.1/os-server-groups?all_projects=True", "", admin); code != http.StatusOK || !strings.Contains(body, group) {
		t.Errorf("administrator listing every project's server groups: code=%d; want the deleted project's group in it", code)
	}
	if _, body := doReq(r, http.MethodGet, "/v2.1/os-server-groups?all_projects=True", "", member); strings.Contains(body, group) {
		t.Error("member listing with all_projects: another project's group is in it")
	}
	// Then shows it by id, as the client's delete looks it up before deleting it; a member cannot.
	if code, body := doReq(r, http.MethodGet, "/v2.1/os-server-groups/"+group, "", admin); code != http.StatusOK || !strings.Contains(body, group) {
		t.Errorf("administrator showing a deleted project's server group: code=%d body=%s; want 200", code, body)
	}
	if code, body := doReq(r, http.MethodGet, "/v2.1/os-server-groups/"+group, "", member); code != http.StatusNotFound {
		t.Errorf("member of another project showing the server group: code=%d body=%s; want 404", code, body)
	}
	if code, body := doReq(r, http.MethodDelete, "/v2.1/os-server-groups/"+group, "", member); code != http.StatusNotFound {
		t.Errorf("member of another project deleting the server group: code=%d body=%s; want 404", code, body)
	}
	if code, body := doReq(r, http.MethodDelete, "/v2.1/os-server-groups/"+group, "", admin); code != http.StatusNoContent {
		t.Errorf("administrator deleting a deleted project's server group: code=%d body=%s; want 204", code, body)
	}
	if n := count("SELECT count(*) FROM server_groups WHERE project_id = $1"); n != 0 {
		t.Errorf("server groups of the deleted project: %d; want none", n)
	}

	if code, body := doReq(r, http.MethodDelete, "/v2.1/os-quota-sets/"+gone, "", member); code != http.StatusForbidden {
		t.Errorf("member deleting quotas: code=%d body=%s; want 403", code, body)
	}
	if code, body := doReq(r, http.MethodDelete, "/v2.1/os-quota-sets/"+gone, "", admin); code != http.StatusAccepted {
		t.Errorf("administrator deleting a deleted project's quotas: code=%d body=%s; want 202", code, body)
	}
	if n := count("SELECT count(*) FROM quotas WHERE project_id = $1"); n != 0 {
		t.Errorf("quotas of the deleted project: %d; want none", n)
	}
	// A name still resolves through Keystone's projects, so one that names nothing is 404.
	if code, body := doReq(r, http.MethodDelete, "/v2.1/os-quota-sets/no-such-project", "", admin); code != http.StatusNotFound {
		t.Errorf("administrator deleting the quotas of an unknown project name: code=%d body=%s; want 404", code, body)
	}
}

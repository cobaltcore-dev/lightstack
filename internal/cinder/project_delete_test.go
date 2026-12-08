package cinder

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// TestDeletedProjectStorageIsDeletableByAdmin pins SPEC-035 FR-027 for block storage: a deleted
// project's volume, snapshot and volume group stay showable and deletable by an administrator by id,
// as upstream's admin_or_owner policy allows, while a member of another project still cannot reach
// them.
func TestDeletedProjectStorageIsDeletableByAdmin(t *testing.T) {
	requireDB(t)
	ctx := t.Context()
	r := newCinderTestRouter()
	gone := cinderProject(t, nil)
	owner := cinderAuthHdr(gone, seededUserID)
	created := func(path, body, key string) string {
		t.Helper()
		code, resp := doReq(r, http.MethodPost, path, body, owner)
		var out map[string]struct {
			ID string `json:"id"`
		}
		if code != http.StatusAccepted || json.Unmarshal([]byte(resp), &out) != nil || out[key].ID == "" {
			t.Fatalf("create %s: code=%d body=%s", key, code, resp)
		}
		return out[key].ID
	}
	volume := created("/v3/volumes", volumeCreateBody("orphan", ""), "volume")
	snapVolume := created("/v3/volumes", volumeCreateBody("orphan-source", ""), "volume")
	snapshot := created("/v3/snapshots", fmt.Sprintf(`{"snapshot":{"volume_id":%q}}`, snapVolume), "snapshot")
	group := uuid.NewString()
	if _, err := testPool.Exec(ctx, `INSERT INTO volume_groups (id, project_id, group_type, status) VALUES ($1, $2, 'default', 'available')`,
		group, gone); err != nil {
		t.Fatalf("volume group: %v", err)
	}
	// Deleted as Keystone deletes it: its storage stays.
	if _, err := testPool.Exec(ctx, `DELETE FROM projects WHERE id = $1`, gone); err != nil {
		t.Fatalf("delete the project: %v", err)
	}

	member := map[string]string{"X-Test-Project": seededProjectID, "X-Test-User": seededUserID, "X-Test-Roles": "member"}
	admin := cinderAuthHdr(seededProjectID, seededUserID)
	// An administrator finds them first: every listing takes all_tenants, as upstream's.
	for _, tc := range []struct{ path, id string }{
		{"/v3/volumes?all_tenants=1", volume},
		{"/v3/snapshots?all_tenants=1", snapshot},
		{"/v3/snapshots/detail?all_tenants=1", snapshot},
		{"/v3/groups?all_tenants=1", group},
	} {
		if code, body := doReq(r, http.MethodGet, tc.path, "", admin); code != http.StatusOK || !strings.Contains(body, tc.id) {
			t.Errorf("administrator listing %s: code=%d; want the deleted project's %s in it", tc.path, code, tc.id)
		}
		if _, body := doReq(r, http.MethodGet, tc.path, "", member); strings.Contains(body, tc.id) {
			t.Errorf("member listing %s: another project's %s is in it; all_tenants is for administrators", tc.path, tc.id)
		}
	}
	for _, tc := range []struct{ path, table, id string }{
		{"/v3/snapshots/" + snapshot, "snapshots", snapshot},
		{"/v3/volumes/" + volume, "volumes", volume},
		{"/v3/groups/" + group, "volume_groups", group},
	} {
		// Each is shown by id first, as the client's delete looks it up before deleting it.
		if code, body := doReq(r, http.MethodGet, tc.path, "", admin); code != http.StatusOK || !strings.Contains(body, tc.id) {
			t.Errorf("administrator showing %s of a deleted project: code=%d body=%s; want 200", tc.path, code, body)
		}
		if code, body := doReq(r, http.MethodGet, tc.path, "", member); code != http.StatusNotFound {
			t.Errorf("member of another project showing %s: code=%d body=%s; want 404", tc.path, code, body)
		}
		if code, body := doReq(r, http.MethodDelete, tc.path, "", member); code != http.StatusNotFound {
			t.Errorf("member of another project deleting %s: code=%d body=%s; want 404", tc.path, code, body)
		}
		if code, body := doReq(r, http.MethodDelete, tc.path, "", admin); code/100 != 2 {
			t.Errorf("administrator deleting %s of a deleted project: code=%d body=%s; want 2xx", tc.path, code, body)
		}
		var n int
		if err := testPool.QueryRow(ctx, "SELECT count(*) FROM "+tc.table+" WHERE id = $1", tc.id).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s %s after the administrator's delete: %d rows (%v); want none", tc.table, tc.id, n, err)
		}
	}
}

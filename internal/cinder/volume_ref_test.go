package cinder

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"
)

// TestVolumeIDMatchWinsOverName pins that a volume named after another volume's id never shadows it:
// show and delete both resolve the id first and fall back to a name in the caller's project only when
// no volume the caller may reach has that id. The name holder is inserted first, so a lookup without
// the precedence finds it first. The backing store must be asked to delete the target, never the holder.
func TestVolumeIDMatchWinsOverName(t *testing.T) {
	requireDB(t)
	ctx := t.Context()
	fake := &fakeBacking{}
	_, r := backingRouter(t, fake, testNodeName)
	insert := func(id, name, project string) {
		t.Helper()
		if _, err := testPool.Exec(ctx,
			`INSERT INTO volumes (id, name, project_id, user_id, size_gb, status) VALUES ($1, $2, $3, $4, 1, 'available')`,
			id, name, project, seededUserID); err != nil {
			t.Fatalf("volume %s: %v", id, err)
		}
	}
	remaining := func(id string) int {
		t.Helper()
		var n int
		if err := testPool.QueryRow(ctx, "SELECT count(*) FROM volumes WHERE id = $1", id).Scan(&n); err != nil {
			t.Fatalf("count volume %s: %v", id, err)
		}
		return n
	}
	shownID := func(hdr map[string]string, ref string) string {
		t.Helper()
		code, body := doReq(r, http.MethodGet, "/v3/volumes/"+ref, "", hdr)
		var out struct {
			Volume struct {
				ID string `json:"id"`
			} `json:"volume"`
		}
		if code != http.StatusOK || json.Unmarshal([]byte(body), &out) != nil {
			t.Fatalf("show %s: code=%d body=%s", ref, code, body)
		}
		return out.Volume.ID
	}

	t.Run("administrator, another project's id", func(t *testing.T) {
		mine, other := cinderProject(t, nil), cinderProject(t, nil)
		target, holder := uuid.NewString(), uuid.NewString()
		insert(holder, target, mine)
		insert(target, "target", other)
		admin := cinderAuthHdr(mine, seededUserID)

		if got := shownID(admin, target); got != target {
			t.Errorf("show %s as administrator: got volume %s; want the volume with that id", target, got)
		}
		if code, body := doReq(r, http.MethodDelete, "/v3/volumes/"+target, "", admin); code != http.StatusNoContent {
			t.Fatalf("delete %s as administrator: code=%d body=%s; want 204", target, code, body)
		}
		if remaining(target) != 0 || remaining(holder) != 1 {
			t.Errorf("after deleting %s: target rows=%d holder rows=%d; want the target gone and the volume named after it kept",
				target, remaining(target), remaining(holder))
		}
		if deleted := fake.calls(&fake.deleted); slices.Contains(deleted, holder) || !slices.Contains(deleted, target) {
			t.Errorf("backing deletions %v; want %s and not %s", deleted, target, holder)
		}
	})

	t.Run("member, same project", func(t *testing.T) {
		project := cinderProject(t, nil)
		target, holder := uuid.NewString(), uuid.NewString()
		insert(holder, target, project)
		insert(target, "target", project)
		member := map[string]string{"X-Test-Project": project, "X-Test-User": seededUserID, "X-Test-Roles": "member"}

		if got := shownID(member, target); got != target {
			t.Errorf("show %s as member: got volume %s; want the volume with that id", target, got)
		}
		if code, body := doReq(r, http.MethodDelete, "/v3/volumes/"+target, "", member); code != http.StatusNoContent {
			t.Fatalf("delete %s as member: code=%d body=%s; want 204", target, code, body)
		}
		if remaining(target) != 0 || remaining(holder) != 1 {
			t.Errorf("after deleting %s: target rows=%d holder rows=%d; want the target gone and the volume named after it kept",
				target, remaining(target), remaining(holder))
		}
		if deleted := fake.calls(&fake.deleted); slices.Contains(deleted, holder) || !slices.Contains(deleted, target) {
			t.Errorf("backing deletions %v; want %s and not %s", deleted, target, holder)
		}
	})

	t.Run("a name still resolves in the caller's project", func(t *testing.T) {
		project := cinderProject(t, nil)
		id := uuid.NewString()
		insert(id, "by-name", project)
		member := map[string]string{"X-Test-Project": project, "X-Test-User": seededUserID, "X-Test-Roles": "member"}
		if got := shownID(member, "by-name"); got != id {
			t.Errorf("show by name: got volume %s; want %s", got, id)
		}
		if code, body := doReq(r, http.MethodDelete, "/v3/volumes/by-name", "", member); code != http.StatusNoContent || remaining(id) != 0 {
			t.Errorf("delete by name: code=%d body=%s rows=%d; want 204 and the volume gone", code, body, remaining(id))
		}
	})
}

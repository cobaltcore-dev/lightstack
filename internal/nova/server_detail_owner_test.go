package nova

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
)

// A server can outlive its owner: instances.user_id is nullable and ON DELETE SET NULL
// (migration 001), so deleting the user leaves the row ownerless. The detail listing scanned the
// column into a plain string, and one such row failed the whole page with 500 — upstream lists
// the server, and so must Lightstack.
//
// Found on PR #124: the PostgreSQL test database is shared by every package's test binary, and
// another package seeded an instance in this project without a user_id, so the run failed
// depending on timing (CI run 46890863390, TestServerReport_NoPortOmitsTheKey). The listing must
// not depend on who else writes to the table.
func TestServerDetailListsAServerWithoutAnOwner(t *testing.T) {
	requireDB(t)
	r := newNovaTestRouter()
	id := uuid.NewString()
	mustExecNova(t, `INSERT INTO instances (id, name, project_id, status) VALUES ($1, 'ownerless', $2, 'ACTIVE')`,
		id, seededProjectID)
	t.Cleanup(func() { mustExecNova(t, "DELETE FROM instances WHERE id = $1", id) })

	// Show already tolerates the missing owner (it reads user_id::text into a NullString); the
	// listing is what returned the 500.
	if code, body := doReq(r, http.MethodGet, "/v2.1/servers/"+id, "", testAuthHdr(seededProjectID, seededUserID)); code != http.StatusOK {
		t.Fatalf("show: code=%d body=%s", code, body)
	}

	code, body := doReq(r, http.MethodGet, "/v2.1/servers/detail", "", testAuthHdr(seededProjectID, seededUserID))
	if code != http.StatusOK {
		t.Fatalf("detail: code=%d body=%s", code, body)
	}
	var found bool
	for _, s := range serversBody(t, body) {
		if s["id"] != id {
			continue
		}
		found = true
		if _, present := s["user_id"]; present {
			t.Errorf("user_id=%v; want the key absent for a server with no owner", s["user_id"])
		}
	}
	if !found {
		t.Fatalf("the ownerless server is not listed: %s", body)
	}
}

package neutron

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/cobaltcore-dev/lightstack/internal/database/dbtest"
	"github.com/google/uuid"
)

// TestRouterIDMatchWinsOverName pins that a router named after another router's id never shadows it on
// show: the id resolves first, and a name in the caller's project only when no router the caller may
// reach has that id. The name holder is inserted first, so a lookup without the precedence finds it
// first.
func TestRouterIDMatchWinsOverName(t *testing.T) {
	requireDB(t)
	r := newNeutronTestRouter()
	project := func() string {
		t.Helper()
		id := uuid.NewString()
		mustExec(t, `INSERT INTO projects (id, name, description) VALUES ($1, $2, '')`, id, "router-ref-"+id[:8])
		t.Cleanup(func() { dbtest.DeleteProject(t, testPool, id) })
		return id
	}
	shownID := func(hdr map[string]string, ref string) string {
		t.Helper()
		code, body := doReq(r, http.MethodGet, "/v2.0/routers/"+ref, hdr)
		var out struct {
			Router struct {
				ID string `json:"id"`
			} `json:"router"`
		}
		if code != http.StatusOK || json.Unmarshal([]byte(body), &out) != nil {
			t.Fatalf("show %s: code=%d body=%s", ref, code, body)
		}
		return out.Router.ID
	}

	for _, tc := range []struct {
		name  string
		role  string
		other bool // the target sits in another project than the caller's
	}{
		{"administrator, another project's id", "admin", true},
		{"member, same project", "member", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mine := project()
			targetProject := mine
			if tc.other {
				targetProject = project()
			}
			target, holder := uuid.NewString(), uuid.NewString()
			mustExec(t, `INSERT INTO routers (id, name, project_id) VALUES ($1, $2, $3)`, holder, target, mine)
			mustExec(t, `INSERT INTO routers (id, name, project_id) VALUES ($1, 'target', $2)`, target, targetProject)
			hdr := map[string]string{"X-Test-Project": mine, "X-Test-Roles": tc.role}
			if got := shownID(hdr, target); got != target {
				t.Errorf("show %s: got router %s; want the router with that id", target, got)
			}
		})
	}
}

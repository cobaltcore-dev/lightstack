package nova

import (
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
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
	mustExecNova(t, `INSERT INTO instances (id, name, project_id, status, power_state, locked) VALUES ($1, 'ownerless', $2, 'ACTIVE', NULL, NULL)`,
		id, seededProjectID)
	t.Cleanup(func() { mustExecNova(t, "DELETE FROM instances WHERE id = $1", id) })

	// Show already tolerates the missing owner (it reads user_id::text into a NullString); the
	// listing is what returned the 500.
	if code, body := doReq(r, http.MethodGet, "/v2.1/servers/"+id, "", testAuthHdr(seededProjectID, seededUserID)); code != http.StatusOK {
		t.Fatalf("show: code=%d body=%s", code, body)
	} else {
		assertServerNullableDefaults(t, "show", serverBody(t, body))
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
		assertServerNullableDefaults(t, "detail", s)
	}
	if !found {
		t.Fatalf("the ownerless server is not listed: %s", body)
	}
}

func assertServerNullableDefaults(t *testing.T, where string, server map[string]any) {
	t.Helper()
	if got, ok := server["OS-EXT-STS:power_state"].(float64); !ok || got != 0 {
		t.Errorf("%s power_state=%v; want 0 when the column is NULL", where, server["OS-EXT-STS:power_state"])
	}
	if got, ok := server["locked"].(bool); !ok || got {
		t.Errorf("%s locked=%v; want false when the column is NULL", where, server["locked"])
	}
}

func TestRebuildResponseToleratesMissingFlavor(t *testing.T) {
	requireDB(t)
	imageID := seedImageFor(t, seededProjectID)
	id := uuid.NewString()
	mustExecNova(t, `INSERT INTO instances (id, name, project_id, status)
		VALUES ($1, 'flavorless-rebuild', $2, 'ACTIVE')`, id, seededProjectID)
	t.Cleanup(func() { mustExecNova(t, "DELETE FROM instances WHERE id = $1", id) })

	// Rebuild doesn't need a flavor lookup. Use real mode so the handler returns without
	// scheduling the stub-mode background status transition.
	gin.SetMode(gin.TestMode)
	svc := NewService(testPool, "", "real", nil)
	r := gin.New()
	r.Use(testAuthMiddleware())
	svc.RegisterRoutes(&r.RouterGroup)

	body := "{\"rebuild\":{\"imageRef\":\"" + imageID + "\"}}"
	code, response := doReq(r, http.MethodPost, "/v2.1/servers/"+id+"/action", body,
		testAuthHdr(seededProjectID, seededUserID))
	if code != http.StatusOK {
		t.Fatalf("rebuild: code=%d body=%s; want 200", code, response)
	}
	server := serverBody(t, response)
	if _, present := server["flavor"]; present {
		t.Errorf("flavor=%v; want the flavor key omitted when flavor_id is NULL", server["flavor"])
	}
	if _, present := server["user_id"]; present {
		t.Errorf("user_id=%v; want the user_id key omitted when user_id is NULL", server["user_id"])
	}
	if image, ok := server["image"].(map[string]any); !ok || image["id"] != imageID {
		t.Errorf("image=%v; want the rebuilt image id %s", server["image"], imageID)
	}
}

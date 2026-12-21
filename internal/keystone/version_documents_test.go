package keystone

import (
	"testing"

	"github.com/cobaltcore-dev/lightstack/internal/apiversion/apiversiontest"
	"github.com/gin-gonic/gin"
)

// TestIdentityVersionDocument pins SPEC-036 FR-009 for Identity's /v3 document. The root document
// is built in cmd/lightstack (identity_root_test.go).
func TestIdentityVersionDocument(t *testing.T) {
	for label, rel := range apiversiontest.Entries(t) {
		t.Run(label, func(t *testing.T) {
			svc := NewService(nil, rel, NewAuthService(nil, "test", 0))
			r := apiversiontest.Engine(map[string]gin.HandlerFunc{"/v3": svc.GetVersion})
			apiversiontest.AssertDocument(t, label+" GET /v3", apiversiontest.Get(r, "/v3", nil).Body.Bytes(),
				apiversiontest.IdentityV3(rel.Identity.Version))
		})
	}
}

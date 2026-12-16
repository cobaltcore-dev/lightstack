package placement

import (
	"testing"

	"github.com/cobaltcore-dev/lightstack/internal/apiversion/apiversiontest"
	"github.com/gin-gonic/gin"
)

// TestPlacementVersionDocuments pins SPEC-036 FR-009 for Placement's two documents.
func TestPlacementVersionDocuments(t *testing.T) {
	for label, rel := range apiversiontest.Entries(t) {
		t.Run(label, func(t *testing.T) {
			svc := NewService(rel)
			r := apiversiontest.Engine(map[string]gin.HandlerFunc{"/": svc.GetVersions, "/v1": svc.GetVersion})
			v := apiversiontest.PlacementVersion(rel.Placement)
			apiversiontest.AssertDocument(t, label+" GET /", apiversiontest.Get(r, "/", nil).Body.Bytes(),
				map[string]any{"versions": []any{v}})
			apiversiontest.AssertDocument(t, label+" GET /v1", apiversiontest.Get(r, "/v1", nil).Body.Bytes(),
				map[string]any{"version": v})
		})
	}
}

package glance

import (
	"testing"

	"github.com/cobaltcore-dev/lightstack/internal/apiversion/apiversiontest"
	"github.com/cobaltcore-dev/lightstack/pkg/storage"
	"github.com/gin-gonic/gin"
)

// TestImageVersionDocuments pins SPEC-036 FR-009 for Image: the root lists every version of the
// entry, in order; /v2 shows the first, the CURRENT one, as before the table existed (T001).
func TestImageVersionDocuments(t *testing.T) {
	for label, rel := range apiversiontest.Entries(t) {
		t.Run(label, func(t *testing.T) {
			svc, err := NewService(nil, rel, "stub", "", "", storage.S3Options{}, nil)
			if err != nil {
				t.Fatal(err)
			}
			r := apiversiontest.Engine(map[string]gin.HandlerFunc{"/": svc.GetVersions, "/v2": svc.GetVersionV2})
			apiversiontest.AssertDocument(t, label+" GET /", apiversiontest.Get(r, "/", nil).Body.Bytes(),
				apiversiontest.ImageVersions(rel.Image))
			apiversiontest.AssertDocument(t, label+" GET /v2", apiversiontest.Get(r, "/v2", nil).Body.Bytes(),
				apiversiontest.ImageV2(rel.Image))
		})
	}
}

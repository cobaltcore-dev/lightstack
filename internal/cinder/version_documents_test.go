package cinder

import (
	"testing"

	"github.com/cobaltcore-dev/lightstack/internal/apiversion/apiversiontest"
	"github.com/cobaltcore-dev/lightstack/internal/reservation"
	"github.com/gin-gonic/gin"
)

func TestBlockStorageVersionDocuments(t *testing.T) {
	for label, rel := range apiversiontest.Entries(t) {
		t.Run(label, func(t *testing.T) {
			svc := NewService(nil, rel, "stub", "", "", reservation.NewOwner(nil, "test-node"))
			r := apiversiontest.Engine(map[string]gin.HandlerFunc{"/": svc.GetVersions, "/v3": svc.GetVersionV3})
			want := apiversiontest.BlockStorageVersion(rel.BlockStorage)
			apiversiontest.AssertDocument(t, label+" GET /", apiversiontest.Get(r, "/", nil).Body.Bytes(),
				map[string]any{"versions": []any{want}})
			apiversiontest.AssertDocument(t, label+" GET /v3", apiversiontest.Get(r, "/v3", nil).Body.Bytes(),
				map[string]any{"version": want})
		})
	}
}

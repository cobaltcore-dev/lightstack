package neutron

import (
	"encoding/json"
	"testing"

	"github.com/cobaltcore-dev/lightstack/internal/apiversion/apiversiontest"
	"github.com/gin-gonic/gin"
)

// TestNetworkVersionDocuments pins SPEC-036 FR-009 for Network: both version documents and the
// extension list come from the entry; the list renders the entry's aliases in order, each with its
// text and the empty links upstream's entries carry (SPEC-020 T043).
func TestNetworkVersionDocuments(t *testing.T) {
	for label, rel := range apiversiontest.Entries(t) {
		t.Run(label, func(t *testing.T) {
			svc := NewService(nil, rel, "stub", nil)
			r := apiversiontest.Engine(map[string]gin.HandlerFunc{
				"/": svc.ListVersions, "/v2.0": svc.GetVersion, "/v2.0/extensions": svc.ListExtensions,
			})
			v := apiversiontest.NetworkVersion(rel.Network.Version)
			apiversiontest.AssertDocument(t, label+" GET /", apiversiontest.Get(r, "/", nil).Body.Bytes(),
				map[string]any{"versions": []any{v}})
			apiversiontest.AssertDocument(t, label+" GET /v2.0", apiversiontest.Get(r, "/v2.0", nil).Body.Bytes(),
				map[string]any{"version": v})

			body := apiversiontest.Get(r, "/v2.0/extensions", nil).Body.Bytes()
			apiversiontest.AssertDocument(t, label+" GET /v2.0/extensions", body, apiversiontest.NetworkExtensions(rel.Network))
			// AssertDocument ignores links; upstream's entries carry an empty list, and so must these.
			var doc struct {
				Extensions []struct {
					Links *[]any `json:"links"`
				} `json:"extensions"`
			}
			if err := json.Unmarshal(body, &doc); err != nil {
				t.Fatal(err)
			}
			for i, e := range doc.Extensions {
				if e.Links == nil || len(*e.Links) != 0 {
					t.Errorf("%s extension %d: links = %v; want []", label, i, e.Links)
				}
			}
		})
	}
}

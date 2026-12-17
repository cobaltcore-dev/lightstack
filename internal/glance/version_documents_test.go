package glance

import (
	"encoding/json"
	"testing"

	"github.com/cobaltcore-dev/lightstack/internal/apiversion"
	"github.com/cobaltcore-dev/lightstack/internal/apiversion/apiversiontest"
	"github.com/cobaltcore-dev/lightstack/internal/reservation"
	"github.com/cobaltcore-dev/lightstack/pkg/storage"
	"github.com/gin-gonic/gin"
)

// TestImageVersionDocuments pins SPEC-036 FR-009 and SPEC-038 FR-001/FR-002 for Image: the root
// lists every version of the entry, in order; /v2 shows the CURRENT one, wherever the list puts it.
func TestImageVersionDocuments(t *testing.T) {
	for label, rel := range apiversiontest.Entries(t) {
		t.Run(label, func(t *testing.T) {
			svc, err := NewService(nil, rel, storage.ImageStoreOptions{Mode: "stub"}, nil, reservation.NewOwner(nil, testNode))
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

// TestImageVersionListsPerRelease pins the two releases' lists by position (SPEC-038 FR-001,
// FR-002): Gazpacho's 18 entries carry v2.17 CURRENT tenth, after the multi-store block;
// Hibiscus's 19 carry v2.18 CURRENT first.
func TestImageVersionListsPerRelease(t *testing.T) {
	for name, want := range map[string]struct {
		count, at int
		current   string
	}{apiversion.Actual: {19, 0, "v2.18"}, apiversion.Previous: {18, 9, "v2.17"}} {
		t.Run(name, func(t *testing.T) {
			rel, err := apiversion.Select(name)
			if err != nil {
				t.Fatal(err)
			}
			svc, err := NewService(nil, rel, storage.ImageStoreOptions{Mode: "stub"}, nil, reservation.NewOwner(nil, testNode))
			if err != nil {
				t.Fatal(err)
			}
			r := apiversiontest.Engine(map[string]gin.HandlerFunc{"/": svc.GetVersions, "/v2": svc.GetVersionV2})
			var root struct {
				Versions []struct{ ID, Status string } `json:"versions"`
			}
			if err := json.Unmarshal(apiversiontest.Get(r, "/", nil).Body.Bytes(), &root); err != nil {
				t.Fatal(err)
			}
			if len(root.Versions) != want.count || root.Versions[want.at].ID != want.current ||
				root.Versions[want.at].Status != "CURRENT" {
				t.Errorf("GET / = %+v; want %d entries with %s CURRENT at index %d", root.Versions, want.count, want.current, want.at)
			}
			var v2 struct {
				Version struct{ ID, Status string } `json:"version"`
			}
			if err := json.Unmarshal(apiversiontest.Get(r, "/v2", nil).Body.Bytes(), &v2); err != nil {
				t.Fatal(err)
			}
			if v2.Version.ID != want.current || v2.Version.Status != "CURRENT" {
				t.Errorf("GET /v2 = %+v; want %s CURRENT", v2.Version, want.current)
			}
		})
	}
}

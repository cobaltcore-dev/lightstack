package glance

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/cobaltcore-dev/lightstack/internal/apiversion"
)

type storeDoc struct {
	ID          string         `json:"id"`
	Description string         `json:"description"`
	Default     any            `json:"default"`
	Type        string         `json:"type"`
	Properties  map[string]any `json:"properties"`
	Weight      *int           `json:"weight"`
}

func storesOf(t *testing.T, body string) []storeDoc {
	t.Helper()
	var doc struct {
		Stores []storeDoc `json:"stores"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return doc.Stores
}

// Store discovery at upstream's paths: the configured stores in the order of the storage mode,
// the first marked default with upstream's string "true"; the detail adds type, the per-type
// properties and weight, for administrators and the service role (SPEC-038 FR-013, research R6).
func TestStoreDiscovery(t *testing.T) {
	rel, _ := apiversion.Select(apiversion.Actual)
	wantProps := map[string][]string{
		"file": {"data_dir", "chunk_size", "thin_provisioning"},
		"s3":   {"s3_store_large_object_size", "s3_store_large_object_chunk_size", "s3_store_thread_pools"},
		"rbd":  {"chunk_size", "pool", "thin_provisioning", "fsid"},
	}
	typeOf := map[string]string{"local": "file", "s3": "s3", "rbd": "rbd"}
	descOf := map[string]string{"local": "Local filesystem store", "s3": "S3-compatible object store", "rbd": "Ceph RBD store"}
	for mode, ids := range map[string][]string{
		"stub": {"local"}, "local": {"local"}, "s3": {"s3"}, "local,s3": {"local", "s3"}, "local,rbd": {"local", "rbd"},
	} {
		t.Run(mode, func(t *testing.T) {
			r := newGlanceTestRouterForService(t, newGlanceTestServiceFor(t, rel, mode))

			code, body := doReq(r, http.MethodGet, "/info/stores", memberHdr())
			if code != http.StatusOK {
				t.Fatalf("GET /info/stores = %d %s", code, body)
			}
			stores := storesOf(t, body)
			if len(stores) != len(ids) {
				t.Fatalf("stores = %+v; want %v", stores, ids)
			}
			for i, s := range stores {
				if s.ID != ids[i] || s.Description != descOf[s.ID] {
					t.Errorf("store %d = %+v; want id %s, description %q", i, s, ids[i], descOf[ids[i]])
				}
				if wantDefault := i == 0; (s.Default == "true") != wantDefault || (!wantDefault && s.Default != nil) {
					t.Errorf("store %s default = %#v; want %q only on the first", s.ID, s.Default, "true")
				}
			}

			for _, role := range []string{"admin", "service"} {
				code, body = doReq(r, http.MethodGet, "/info/stores/detail", hdr(seededProjectID, role))
				if code != http.StatusOK {
					t.Fatalf("detail as %s = %d %s", role, code, body)
				}
				for _, s := range storesOf(t, body) {
					if s.Type != typeOf[s.ID] || s.Weight == nil || *s.Weight != 0 {
						t.Errorf("detail %s = type %q weight %v; want %q, 0", s.ID, s.Type, s.Weight, typeOf[s.ID])
					}
					for _, key := range wantProps[s.Type] {
						if _, ok := s.Properties[key]; !ok {
							t.Errorf("detail %s lacks property %s: %v", s.ID, key, s.Properties)
						}
					}
				}
			}
			if code, _ := doReq(r, http.MethodGet, "/info/stores/detail", memberHdr()); code != http.StatusForbidden {
				t.Errorf("detail as member = %d; want 403", code)
			}
		})
	}
}

// Import methods at upstream's path, with upstream's body, for any authenticated caller.
func TestImportMethodsDiscovery(t *testing.T) {
	rel, _ := apiversion.Select(apiversion.Previous)
	r := newGlanceTestRouterForService(t, newGlanceTestServiceFor(t, rel, "stub"))
	code, body := doReq(r, http.MethodGet, "/info/import", memberHdr())
	want := `{"import-methods":{"description":"Import methods available.","type":"array","value":["glance-direct","web-download"]}}`
	if code != http.StatusOK || !jsonEqual(body, want) {
		t.Errorf("GET /info/import = %d %s; want 200 %s", code, body, want)
	}
}

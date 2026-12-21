package glance

import (
	"net/http"
	"strings"
	"testing"

	"github.com/cobaltcore-dev/lightstack/internal/apiversion"
	"github.com/google/uuid"
)

// POST /v2/images/{id}/import checks the request as upstream does, the same in both releases
// (glance/api/v2/images.py): the body first, before the image is looked up — a method, its name, a
// name among the enabled methods — then the image: active, then the status the method needs, then
// the formats. A refused import changes nothing (SPEC-038 FR-023).
func TestImportChecks(t *testing.T) {
	requireDB(t)
	for _, name := range apiversion.Names() {
		t.Run(name, func(t *testing.T) {
			rel, _ := apiversion.Select(name)
			r := newGlanceTestRouterForService(t, newGlanceTestServiceFor(t, rel, "stub"))
			post := func(id, body string) (int, string) {
				return doReqBody(r, http.MethodPost, "/images/"+id+"/import", body, memberHdr())
			}

			t.Run("body before the image", func(t *testing.T) {
				missing := uuid.NewString() // no such image: the body is refused first
				for _, tc := range []struct{ body, msg string }{
					{`{}`, "Import request requires a 'method' field."},
					{`{"method":{}}`, "Import request requires a 'name' field."},
					{`{"method":{"name":"copy-image"}}`, "Unknown import method name 'copy-image'."},
					{`{"method":{"name":""}}`, "Unknown import method name ''."},
				} {
					if code, body := post(missing, tc.body); code != http.StatusBadRequest || !strings.Contains(body, tc.msg) {
						t.Errorf("%s = %d %s; want 400 %q", tc.body, code, body, tc.msg)
					}
				}
			})

			t.Run("image checks in upstream's order", func(t *testing.T) {
				const (
					isActive = "Image with status active cannot be target for import"
					staged   = "Image needs to be staged before 'glance-direct' method can be used"
					queued   = "Image needs to be in 'queued' state to use 'web-download' method"
					noCF     = "'container_format' needs to be set before import"
					noDF     = "'disk_format' needs to be set before import"
				)
				for _, tc := range []struct{ method, status, disk, container, msg string }{
					{"glance-direct", "active", "raw", "bare", isActive},
					{"web-download", "active", "raw", "bare", isActive},
					{"glance-direct", "queued", "raw", "bare", staged},
					{"glance-direct", "killed", "raw", "bare", staged},
					{"glance-direct", "saving", "raw", "bare", staged},
					{"web-download", "killed", "raw", "bare", queued},
					{"web-download", "uploading", "raw", "bare", queued},
					{"glance-direct", "uploading", "raw", "", noCF},
					{"glance-direct", "uploading", "", "bare", noDF},
				} {
					id := importImage(t, tc.status, tc.disk, tc.container)
					code, body := post(id, importBody(tc.method, "http://203.0.113.9/x"))
					if code != http.StatusConflict || !strings.Contains(body, tc.msg) {
						t.Errorf("%s on %s/%q/%q = %d %s; want 409 %q", tc.method, tc.status, tc.disk, tc.container, code, body, tc.msg)
					}
					if status, _, _ := imageRow(t, id); status != tc.status {
						t.Errorf("%s on %s left the image %s", tc.method, tc.status, status)
					}
				}
			})

			t.Run("glance-direct imports a staged image", func(t *testing.T) {
				id := importImage(t, "uploading", "raw", "bare")
				if code, body := post(id, importBody("glance-direct", "")); code != http.StatusAccepted {
					t.Fatalf("glance-direct on a staged image = %d %s; want 202", code, body)
				}
				if status, _, _ := imageRow(t, id); status != "active" {
					t.Errorf("after glance-direct the image is %s; want active", status)
				}
			})

			t.Run("another project's image", func(t *testing.T) {
				id := importImage(t, "uploading", "raw", "bare")
				if code, _ := doReqBody(r, http.MethodPost, "/images/"+id+"/import",
					importBody("glance-direct", ""), hdr(otherCacheProject, "member")); code != http.StatusNotFound {
					t.Errorf("glance-direct on another project's image = %d; want 404", code)
				}
			})
		})
	}
}

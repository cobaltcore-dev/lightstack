package nova

import (
	"net/http"
	"testing"

	"github.com/cobaltcore-dev/lightstack/internal/apiversion"
	"github.com/cobaltcore-dev/lightstack/internal/apiversion/apiversiontest"
	"github.com/gin-gonic/gin"
)

// TestComputeVersionDocuments pins SPEC-036 FR-009–FR-012 for Compute: both documents, both
// headers and the 406 come from the entry the service was built with, and nothing else.
func TestComputeVersionDocuments(t *testing.T) {
	for label, rel := range apiversiontest.Entries(t) {
		t.Run(label, func(t *testing.T) {
			svc := NewService(nil, rel, "", "stub", nil)
			c := rel.Compute
			min, max := c.Min.String(), c.Max.String()
			r := apiversiontest.Engine(map[string]gin.HandlerFunc{"/": svc.ListVersions, "/v2.1": svc.GetVersion})
			// The negotiated surface: the middleware ahead of a handler that touches nothing.
			r.GET("/v2.1/probe", svc.microversionMiddleware(), func(c *gin.Context) { c.Status(http.StatusOK) })

			w := apiversiontest.Get(r, "/", nil)
			apiversiontest.AssertDocument(t, label+" GET /", w.Body.Bytes(),
				map[string]any{"versions": []any{apiversiontest.ComputeVersion(c)}})

			w = apiversiontest.Get(r, "/v2.1", nil)
			apiversiontest.AssertDocument(t, label+" GET /v2.1", w.Body.Bytes(),
				map[string]any{"version": apiversiontest.ComputeVersion(c)})
			assertComputeHeaders(t, label+" GET /v2.1", w.Header(), max, min)

			// Not negotiated: the maximum applies (register entry 2).
			w = apiversiontest.Get(r, "/v2.1/probe", nil)
			if w.Code != http.StatusOK {
				t.Errorf("%s no header: code %d; want 200", label, w.Code)
			}
			assertComputeHeaders(t, label+" no header", w.Header(), max, min)

			// Both bounds are inside the range; the applied version is echoed.
			for _, v := range []string{min, max} {
				w = apiversiontest.Get(r, "/v2.1/probe", map[string]string{"OpenStack-API-Version": "compute " + v})
				if w.Code != http.StatusOK {
					t.Errorf("%s at %s: code %d; want 200", label, v, w.Code)
				}
				assertComputeHeaders(t, label+" at "+v, w.Header(), v, min)
			}

			// One past each bound is refused, naming the range, with both headers.
			below := apiversion.Microversion{Major: c.Min.Major, Minor: c.Min.Minor - 1}
			above := apiversion.Microversion{Major: c.Max.Major, Minor: c.Max.Minor + 1}
			for _, v := range []apiversion.Microversion{below, above} {
				w = apiversiontest.Get(r, "/v2.1/probe", map[string]string{"OpenStack-API-Version": "compute " + v.String()})
				if w.Code != http.StatusNotAcceptable {
					t.Errorf("%s at %s: code %d; want 406", label, v, w.Code)
				}
				apiversiontest.AssertDocument(t, label+" 406 at "+v.String(), w.Body.Bytes(), map[string]any{
					"computeFault": map[string]any{"code": 406, "message": "Version " + v.String() +
						" is not supported by the API. Minimum is " + min + " and maximum is " + max + "."},
				})
				assertComputeHeaders(t, label+" 406 at "+v.String(), w.Header(), max, min)
			}
		})
	}
}

func assertComputeHeaders(t *testing.T, label string, h http.Header, version, minimum string) {
	t.Helper()
	if got := h.Get("OpenStack-API-Version"); got != "compute "+version {
		t.Errorf("%s: OpenStack-API-Version = %q; want %q", label, got, "compute "+version)
	}
	if got := h.Get("OpenStack-API-Minimum-Version"); got != "compute "+minimum {
		t.Errorf("%s: OpenStack-API-Minimum-Version = %q; want %q", label, got, "compute "+minimum)
	}
}

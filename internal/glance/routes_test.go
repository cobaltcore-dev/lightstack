package glance

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/cobaltcore-dev/lightstack/internal/apiversion/apiversiontest"
)

// allowSet is a 405's Allow header as a set: RFC 9110 gives the list no order, and gin writes
// it in its method trees' order where upstream writes a fixed string.
func allowSet(h string) []string {
	var out []string
	for _, m := range strings.Split(h, ",") {
		if m = strings.TrimSpace(m); m != "" {
			out = append(out, m)
		}
	}
	slices.Sort(out)
	return out
}

// The seven Lightstack-only paths and the POST stage method answer as upstream's router answers
// them, under both values (SPEC-038 FR-012, FR-013, research R3). Every case is the router's own
// answer: no handler runs, so no database is needed.
func TestOldPathsAnswerAsUpstream(t *testing.T) {
	const id = "00000000-0000-0000-0000-00000000abcd"
	for label, rel := range apiversiontest.Entries(t) {
		t.Run(label, func(t *testing.T) {
			r := newGlanceTestRouterForService(t, newGlanceTestServiceFor(t, rel, "stub"))
			for _, tc := range []struct {
				method, path string
				code         int
				allow        []string
			}{
				{http.MethodGet, "/cache/images", http.StatusMethodNotAllowed, []string{"DELETE", "PUT"}},
				{http.MethodPut, "/cache/images/" + id, http.StatusNotFound, nil},
				{http.MethodDelete, "/cache/images/" + id, http.StatusNotFound, nil},
				{http.MethodGet, "/stores", http.StatusNotFound, nil},
				{http.MethodGet, "/stores/info", http.StatusNotFound, nil},
				{http.MethodGet, "/images/" + id + "/import", http.StatusMethodNotAllowed, []string{"POST"}},
				{http.MethodPost, "/images/" + id + "/stage", http.StatusMethodNotAllowed, []string{"PUT"}},
			} {
				w := httptest.NewRecorder()
				r.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
				if w.Code != tc.code {
					t.Errorf("%s %s = %d; want %d", tc.method, tc.path, w.Code, tc.code)
				}
				if tc.allow != nil && !slices.Equal(allowSet(w.Header().Get("Allow")), tc.allow) {
					t.Errorf("%s %s: Allow = %q; want %v", tc.method, tc.path, w.Header().Get("Allow"), tc.allow)
				}
			}
		})
	}
}

// The functions live at upstream's paths, under both values (SPEC-038 FR-013).
func TestUpstreamPathsAreRouted(t *testing.T) {
	for label, rel := range apiversiontest.Entries(t) {
		t.Run(label, func(t *testing.T) {
			r := newGlanceTestRouterForService(t, newGlanceTestServiceFor(t, rel, "stub"))
			routed := map[string]bool{}
			for _, ri := range r.Routes() {
				routed[ri.Method+" "+ri.Path] = true
			}
			for _, want := range []string{
				"GET /info/import", "GET /info/stores", "GET /info/stores/detail",
				"GET /cache", "DELETE /cache", "PUT /cache/:id", "DELETE /cache/:id",
				"PUT /images/:id/stage",
			} {
				if !routed[want] {
					t.Errorf("%s is not routed", want)
				}
			}
		})
	}
}

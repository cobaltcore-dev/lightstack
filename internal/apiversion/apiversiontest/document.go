package apiversiontest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/cobaltcore-dev/lightstack/internal/apiversion"
	"github.com/gin-gonic/gin"
)

// Get serves one request through h and returns the recorder.
func Get(h http.Handler, path string, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

// Engine returns a gin engine in test mode with each handler on GET at its path.
func Engine(routes map[string]gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	for path, h := range routes {
		r.GET(path, h)
	}
	return r
}

// AssertDocument fails t unless the JSON body equals want once every "links" key is removed at
// any depth. Links follow the request's host and port, not the version table, so the version
// documents' tests compare everything else.
func AssertDocument(t *testing.T, label string, body []byte, want any) {
	t.Helper()
	var got any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("%s: body is not JSON (%v): %s", label, err, body)
	}
	// Round-trip want through JSON so its numbers and nesting compare like the decoded body's.
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	var wantDoc any
	if err := json.Unmarshal(raw, &wantDoc); err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	got = withoutLinks(got)
	if !reflect.DeepEqual(got, wantDoc) {
		g, _ := json.Marshal(got)
		t.Errorf("%s:\n got %s\nwant %s", label, g, raw)
	}
}

func withoutLinks(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			if k != "links" {
				out[k] = withoutLinks(e)
			}
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = withoutLinks(e)
		}
		return out
	}
	return v
}

// Entries returns the entries a service's version tests run against, by label: both releases
// ("actual", "previous") and the synthetic one ("synthetic").
func Entries(t *testing.T) map[string]apiversion.Release {
	t.Helper()
	out := map[string]apiversion.Release{"synthetic": Synthetic()}
	for _, name := range apiversion.Names() {
		r, err := apiversion.Select(name)
		if err != nil {
			t.Fatalf("Select(%q): %v", name, err)
		}
		out[name] = r
	}
	return out
}

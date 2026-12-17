package glance_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestGlanceOldPathsAnswerAsUpstream_Contract: the Lightstack-only paths answer as upstream's
// router answers them, under either value (SPEC-038 FR-012, FR-013). Allow is compared as a set.
func TestGlanceOldPathsAnswerAsUpstream_Contract(t *testing.T) {
	skipIfLightstackNotRunning(t)
	client := setupGlanceClient(t)
	image := newImage(t, client, "old-paths")
	for _, tc := range []struct {
		method string
		path   []string
		code   int
		allow  []string
	}{
		{http.MethodGet, []string{"cache", "images"}, http.StatusMethodNotAllowed, []string{"DELETE", "PUT"}},
		{http.MethodDelete, []string{"cache", "images"}, http.StatusNotFound, nil},
		{http.MethodPut, []string{"cache", "images", image.ID}, http.StatusNotFound, nil},
		{http.MethodDelete, []string{"cache", "images", image.ID}, http.StatusNotFound, nil},
		{http.MethodGet, []string{"stores"}, http.StatusNotFound, nil},
		{http.MethodGet, []string{"stores", "info"}, http.StatusNotFound, nil},
		{http.MethodGet, []string{"images", image.ID, "import"}, http.StatusMethodNotAllowed, []string{"POST"}},
	} {
		resp, body := send(t, client, tc.method, client.ServiceURL(tc.path...), nil, nil)
		name := tc.method + " /v2/" + strings.Join(tc.path, "/")
		assert.Equal(t, tc.code, resp.StatusCode, "%s: %s", name, body)
		if tc.allow != nil {
			var got []string
			for _, m := range strings.Split(resp.Header.Get("Allow"), ",") {
				got = append(got, strings.TrimSpace(m))
			}
			slices.Sort(got)
			assert.Equal(t, tc.allow, got, "%s: Allow", name)
		}
	}
}

// TestGlanceDownloadPrefer_Contract: under actual a store that is not configured is refused, under
// previous prefer means nothing; naming the configured default store works under both (SPEC-038
// FR-008–FR-010).
func TestGlanceDownloadPrefer_Contract(t *testing.T) {
	skipIfLightstackNotRunning(t)
	client := setupGlanceClient(t)
	image := newActiveImage(t, client, "prefer")
	stores, body := send(t, client, http.MethodGet, client.ServiceURL("info", "stores"), nil, nil)
	assert.Equal(t, http.StatusOK, stores.StatusCode, body)
	first := firstStoreID(t, body)

	resp, body := send(t, client, http.MethodGet, client.ServiceURL("images", image.ID, "file")+"?prefer="+first, nil, nil)
	assert.Equal(t, http.StatusOK, resp.StatusCode, body)

	want := http.StatusOK
	if selectedRelease(t).Image.StorePreference {
		want = http.StatusBadRequest
	}
	resp, body = send(t, client, http.MethodGet, client.ServiceURL("images", image.ID, "file")+"?prefer=nope", nil, nil)
	assert.Equal(t, want, resp.StatusCode, body)
}

func firstStoreID(t *testing.T, body string) string {
	t.Helper()
	var doc struct {
		Stores []struct {
			ID string `json:"id"`
		} `json:"stores"`
	}
	if err := json.Unmarshal([]byte(body), &doc); err != nil || len(doc.Stores) == 0 {
		t.Fatalf("no store listed: %s (%v)", body, err)
	}
	return doc.Stores[0].ID
}

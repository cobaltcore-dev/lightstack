package glance_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestGlanceCacheMaintenance_Contract: under actual, an administrator cleans (200, no body),
// prunes (200, both counts) and asks for an image's nodes (409); under previous the two POSTs
// answer 405 naming DELETE and PUT, and the nodes path 404 (SPEC-038 FR-004–FR-007). The member
// refusals are covered by the unit tests.
func TestGlanceCacheMaintenance_Contract(t *testing.T) {
	skipIfLightstackNotRunning(t)
	client := setupGlanceClient(t)
	image := newImage(t, client, "cache-maintenance")

	if !selectedRelease(t).Image.CacheMaintenance {
		for _, path := range []string{"clean", "prune"} {
			resp, body := send(t, client, http.MethodPost, client.ServiceURL("cache", path), nil, nil)
			assert.Equal(t, http.StatusMethodNotAllowed, resp.StatusCode, "POST /v2/cache/%s: %s", path, body)
			var allow []string
			for _, m := range strings.Split(resp.Header.Get("Allow"), ",") {
				allow = append(allow, strings.TrimSpace(m))
			}
			slices.Sort(allow)
			assert.Equal(t, []string{"DELETE", "PUT"}, allow, "POST /v2/cache/%s: Allow", path)
		}
		resp, body := send(t, client, http.MethodGet, client.ServiceURL("cache", "nodes", image.ID), nil, nil)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, body)
		return
	}

	resp, body := send(t, client, http.MethodPost, client.ServiceURL("cache", "clean"), nil, nil)
	assert.Equal(t, http.StatusOK, resp.StatusCode, body)
	assert.Empty(t, body)

	resp, body = send(t, client, http.MethodPost, client.ServiceURL("cache", "prune"), nil, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	var pruned map[string]any
	require.NoError(t, json.Unmarshal([]byte(body), &pruned))
	assert.Contains(t, pruned, "total_files_pruned")
	assert.Contains(t, pruned, "total_bytes_pruned")

	resp, body = send(t, client, http.MethodGet, client.ServiceURL("cache", "nodes", image.ID), nil, nil)
	assert.Equal(t, http.StatusConflict, resp.StatusCode, body)
	assert.Contains(t, body, "Centralized caching is not enabled")
}

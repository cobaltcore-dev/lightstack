package glance_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestGlanceCacheAPI_Contract drives the cache API at upstream's paths, under either value
// (SPEC-038 FR-013): queue an active image, list it with numeric times, delete its entry, clear.
func TestGlanceCacheAPI_Contract(t *testing.T) {
	skipIfLightstackNotRunning(t)
	client := setupGlanceClient(t)
	image := newActiveImage(t, client, "cache-contract")

	resp, body := send(t, client, http.MethodPut, client.ServiceURL("cache", image.ID), nil, nil)
	require.Equal(t, http.StatusAccepted, resp.StatusCode, body)

	resp, body = send(t, client, http.MethodGet, client.ServiceURL("cache"), nil, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	var list struct {
		Cached []map[string]any `json:"cached_images"`
		Queued []string         `json:"queued_images"`
	}
	require.NoError(t, json.Unmarshal([]byte(body), &list))
	assert.NotNil(t, list.Queued)
	var entry map[string]any
	for _, e := range list.Cached {
		if e["image_id"] == image.ID {
			entry = e
		}
	}
	require.NotNil(t, entry, "the queued image is not listed: %s", body)
	assert.IsType(t, float64(0), entry["last_accessed"], "last_accessed must be epoch seconds")
	assert.IsType(t, float64(0), entry["last_modified"], "last_modified must be epoch seconds")

	resp, body = send(t, client, http.MethodDelete, client.ServiceURL("cache", image.ID), nil, nil)
	assert.Equal(t, http.StatusNoContent, resp.StatusCode, body)

	resp, body = send(t, client, http.MethodDelete, client.ServiceURL("cache"), nil,
		map[string]string{"x-image-cache-clear-target": "bogus"})
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, body)

	resp, body = send(t, client, http.MethodDelete, client.ServiceURL("cache"), nil, nil)
	assert.Equal(t, http.StatusNoContent, resp.StatusCode, body)
}

// TestGlanceCacheQueueRefusesAnInactiveImage_Contract: only an active image can be cached.
func TestGlanceCacheQueueRefusesAnInactiveImage_Contract(t *testing.T) {
	skipIfLightstackNotRunning(t)
	client := setupGlanceClient(t)
	image := newImage(t, client, "cache-contract-queued")
	resp, body := send(t, client, http.MethodPut, client.ServiceURL("cache", image.ID), nil, nil)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, body)
}

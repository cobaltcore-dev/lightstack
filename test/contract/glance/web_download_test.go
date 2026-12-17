package glance_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/openstack/imageservice/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestGlanceWebDownloadRefusesFilteredSources_Contract: a web-download from loopback, an encoded IP
// or an unspecified address is refused with 400, and the image stays queued (SPEC-038 FR-014,
// FR-022). A successful fetch needs a source the server reaches on a non-loopback address; the
// unit tests and the quickstart cover it.
func TestGlanceWebDownloadRefusesFilteredSources_Contract(t *testing.T) {
	skipIfLightstackNotRunning(t)
	client := setupGlanceClient(t)
	image := newImage(t, client, "web-download-refused")
	for _, uri := range []string{"http://127.0.0.1/x", "http://2130706433/x", "http://0.0.0.0/x"} {
		resp, body := send(t, client, http.MethodPost, client.ServiceURL("images", image.ID, "import"),
			strings.NewReader(`{"method":{"name":"web-download","uri":"`+uri+`"}}`),
			map[string]string{"Content-Type": "application/json"})
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "%s: %s", uri, body)
		assert.Contains(t, body, "URI for web-download does not pass filtering: "+uri)
	}
	got, err := images.Get(client, image.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, images.ImageStatusQueued, got.Status)
}

// TestGlanceTaskImportFromRefusesAFileURI_Contract: an import task naming a file:// source is
// refused with 400 (SPEC-038 FR-015).
func TestGlanceTaskImportFromRefusesAFileURI_Contract(t *testing.T) {
	skipIfLightstackNotRunning(t)
	client := setupGlanceClient(t)
	resp, body := send(t, client, http.MethodPost, client.ServiceURL("tasks"),
		strings.NewReader(`{"type":"import","input":{"import_from":"file:///etc/passwd"}}`),
		map[string]string{"Content-Type": "application/json"})
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, body)
	assert.Contains(t, body, "File based imports are not allowed.")
}

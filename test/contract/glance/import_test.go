package glance_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/openstack/imageservice/v2/imagedata"
	"github.com/gophercloud/gophercloud/openstack/imageservice/v2/imageimport"
	"github.com/gophercloud/gophercloud/openstack/imageservice/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestGlanceStageImageData_Contract stages data with PUT /v2/images/{id}/stage, the one method
// upstream routes there.
func TestGlanceStageImageData_Contract(t *testing.T) {
	skipIfLightstackNotRunning(t)
	client := setupGlanceClient(t)
	image := newImage(t, client, "stage-test-image")
	assert.NoError(t, imagedata.Stage(client, image.ID, strings.NewReader("fake-data-for-staging")).ExtractErr())
}

// TestGlanceImportImage_Contract stages data, then imports it with glance-direct.
func TestGlanceImportImage_Contract(t *testing.T) {
	skipIfLightstackNotRunning(t)
	client := setupGlanceClient(t)
	image := newImage(t, client, "import-test-image")
	require.NoError(t, imagedata.Stage(client, image.ID, strings.NewReader("fake-data")).ExtractErr())
	err := imageimport.Create(client, image.ID, imageimport.CreateOpts{Name: imageimport.GlanceDirectMethod}).ExtractErr()
	assert.NoError(t, err)
}

// TestGlanceGetImageImportInfo_Contract reads the import methods at GET /v2/info/import.
func TestGlanceGetImageImportInfo_Contract(t *testing.T) {
	skipIfLightstackNotRunning(t)
	client := setupGlanceClient(t)
	info, err := imageimport.Get(client).Extract()
	require.NoError(t, err)
	assert.Equal(t, "array", info.ImportMethods.Type)
	assert.ElementsMatch(t, []string{"glance-direct", "web-download"}, info.ImportMethods.Value)
}

// TestGlanceStageRefusesPOST_Contract: POST on the stage path answers 405 naming PUT, as upstream.
func TestGlanceStageRefusesPOST_Contract(t *testing.T) {
	skipIfLightstackNotRunning(t)
	client := setupGlanceClient(t)
	image := newImage(t, client, "stage-post-image")
	resp, body := send(t, client, http.MethodPost, client.ServiceURL("images", image.ID, "stage"),
		strings.NewReader("data"), map[string]string{"Content-Type": "application/octet-stream"})
	assert.Equal(t, http.StatusMethodNotAllowed, resp.StatusCode, body)
	assert.Equal(t, "PUT", resp.Header.Get("Allow"))
}

// TestGlanceImportChecks_Contract: an import is checked as upstream checks it — an unknown method is
// 400 before the image is looked up, glance-direct on an image that was not staged is 409 — and a
// refused import leaves the image queued.
func TestGlanceImportChecks_Contract(t *testing.T) {
	skipIfLightstackNotRunning(t)
	client := setupGlanceClient(t)
	image := newImage(t, client, "import-checks-image")
	url := client.ServiceURL("images", image.ID, "import")
	header := map[string]string{"Content-Type": "application/json"}

	resp, body := send(t, client, http.MethodPost, url, strings.NewReader(`{"method":{"name":"copy-image"}}`), header)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, body)
	assert.Contains(t, body, "Unknown import method name 'copy-image'.")

	resp, body = send(t, client, http.MethodPost, url, strings.NewReader(`{"method":{"name":"glance-direct"}}`), header)
	assert.Equal(t, http.StatusConflict, resp.StatusCode, body)
	assert.Contains(t, body, "Image needs to be staged before 'glance-direct' method can be used")

	got, err := images.Get(client, image.ID).Extract()
	require.NoError(t, err)
	assert.Equal(t, images.ImageStatusQueued, got.Status)
}

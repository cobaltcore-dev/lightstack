package glance_test

import (
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/cobaltcore-dev/lightstack/internal/apiversion"
	"github.com/gophercloud/gophercloud"
	"github.com/gophercloud/gophercloud/openstack/imageservice/v2/imagedata"
	"github.com/gophercloud/gophercloud/openstack/imageservice/v2/images"
	"github.com/stretchr/testify/require"
)

// selectedRelease is the table entry the server under test was started with: CI runs the job once
// per value, with LIGHTSTACK_API_VERSION set for both server and tests (SPEC-036).
func selectedRelease(t *testing.T) apiversion.Release {
	t.Helper()
	rel, err := apiversion.Select(os.Getenv("LIGHTSTACK_API_VERSION"))
	require.NoError(t, err)
	return rel
}

// send makes a raw request with the client's token and returns the response, its body read.
func send(t *testing.T, client *gophercloud.ServiceClient, method, url string, body io.Reader, header map[string]string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, body)
	require.NoError(t, err)
	req.Header.Set("X-Auth-Token", client.TokenID)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp, string(data)
}

// newImage creates a private raw/bare image, deleted when the test ends.
func newImage(t *testing.T, client *gophercloud.ServiceClient, name string) *images.Image {
	t.Helper()
	visibility := images.ImageVisibilityPrivate
	image, err := images.Create(client, images.CreateOpts{
		Name: name, ContainerFormat: "bare", DiskFormat: "raw", Visibility: &visibility,
	}).Extract()
	require.NoError(t, err)
	t.Cleanup(func() { images.Delete(client, image.ID) })
	return image
}

// newActiveImage creates an image and uploads a few bytes, so it is active.
func newActiveImage(t *testing.T, client *gophercloud.ServiceClient, name string) *images.Image {
	t.Helper()
	image := newImage(t, client, name)
	require.NoError(t, imagedata.Upload(client, image.ID, strings.NewReader("contract-bytes")).ExtractErr())
	return image
}

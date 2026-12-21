package glance_test

import (
	"fmt"
	"net"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud"
	"github.com/gophercloud/gophercloud/openstack/imageservice/v2/imagedata"
	"github.com/gophercloud/gophercloud/openstack/imageservice/v2/images"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestGlanceUploadDisconnect_Contract: a client that announces 100 bytes, sends 3 and closes the
// connection leaves the image queued, and a later upload succeeds (SPEC-038 FR-011). The status
// the server records is not observable here: the client is gone.
func TestGlanceUploadDisconnect_Contract(t *testing.T) {
	skipIfLightstackNotRunning(t)
	client := setupGlanceClient(t)
	image := newImage(t, client, "upload-disconnect")

	u, err := url.Parse(client.ServiceURL("images", image.ID, "file"))
	require.NoError(t, err)
	conn, err := net.Dial("tcp", u.Host)
	require.NoError(t, err)
	_, err = fmt.Fprintf(conn, "PUT %s HTTP/1.1\r\nHost: %s\r\nX-Auth-Token: %s\r\n"+
		"Content-Type: application/octet-stream\r\nContent-Length: 100\r\n\r\nabc", u.RequestURI(), u.Host, client.TokenID)
	require.NoError(t, err)
	// Close only once the server has claimed the image, so the image's return to queued below is
	// the undo of this upload and not the state it had before the server read the request.
	assert.Equal(t, images.ImageStatusSaving, waitForStatus(t, client, image.ID, images.ImageStatusSaving))
	require.NoError(t, conn.Close())

	assert.Equal(t, images.ImageStatusQueued, waitForStatus(t, client, image.ID, images.ImageStatusQueued))
	assert.NoError(t, imagedata.Upload(client, image.ID, strings.NewReader("abc")).ExtractErr())
}

// waitForStatus polls the image for up to 5 s until it reads want, and returns the last status read.
func waitForStatus(t *testing.T, client *gophercloud.ServiceClient, id string, want images.ImageStatus) images.ImageStatus {
	t.Helper()
	var status images.ImageStatus
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		got, err := images.Get(client, id).Extract()
		require.NoError(t, err)
		if status = got.Status; status == want {
			break
		}
	}
	return status
}

package contract_test

import (
	"io"
	"net/http"
	"net/url"
	"os"
	"testing"

	"github.com/cobaltcore-dev/lightstack/internal/apiversion"
	"github.com/cobaltcore-dev/lightstack/internal/apiversion/apiversiontest"
	"github.com/stretchr/testify/require"
)

// TestVersionDocumentsServeTheSelectedRelease pins SPEC-036 FR-009–FR-011 and FR-017 against the
// running stack: every version document, Network's extension list and Compute's version headers
// equal the table entry LIGHTSTACK_API_VERSION selects (empty: actual). CI runs it once per value,
// with the stack started on the same value.
func TestVersionDocumentsServeTheSelectedRelease(t *testing.T) {
	SkipIfLightstackNotRunning(t)
	rel, err := apiversion.Select(os.Getenv("LIGHTSTACK_API_VERSION"))
	require.NoError(t, err)

	authURL, err := url.Parse(getEnvOrDefault("OS_AUTH_URL", "http://localhost:35357/v3"))
	require.NoError(t, err)
	at := func(port, path string) string {
		return authURL.Scheme + "://" + authURL.Hostname() + ":" + port + path
	}
	token := SetupOpenStackClient(t).TokenID

	get := func(t *testing.T, u string) (*http.Response, []byte) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, u, nil)
		require.NoError(t, err)
		req.Header.Set("X-Auth-Token", token) // Placement's /v1 and Network's extensions need one
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err, "GET %s", u)
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, resp.StatusCode, "GET %s: %s", u, body)
		return resp, body
	}

	for _, tc := range []struct {
		name string
		url  string
		want any
	}{
		{"Identity /", at("35357", "/"), apiversiontest.IdentityRoot(rel.Identity.Version)},
		{"Identity /v3", at("35357", "/v3"), apiversiontest.IdentityV3(rel.Identity.Version)},
		{"Compute /", at("8774", "/"), map[string]any{"versions": []any{apiversiontest.ComputeVersion(rel.Compute)}}},
		{"Compute /v2.1", at("8774", "/v2.1"), map[string]any{"version": apiversiontest.ComputeVersion(rel.Compute)}},
		{"Network /", at("9696", "/"), map[string]any{"versions": []any{apiversiontest.NetworkVersion(rel.Network.Version)}}},
		{"Network /v2.0", at("9696", "/v2.0"), map[string]any{"version": apiversiontest.NetworkVersion(rel.Network.Version)}},
		{"Network /v2.0/extensions", at("9696", "/v2.0/extensions"), apiversiontest.NetworkExtensions(rel.Network)},
		{"Block Storage /", at("8776", "/"), map[string]any{"versions": []any{apiversiontest.BlockStorageVersion(rel.BlockStorage)}}},
		{"Block Storage /v3", at("8776", "/v3"), map[string]any{"version": apiversiontest.BlockStorageVersion(rel.BlockStorage)}},
		{"Image /", at("9292", "/"), apiversiontest.ImageVersions(rel.Image)},
		{"Image /v2", at("9292", "/v2"), apiversiontest.ImageV2(rel.Image)},
		{"Placement /", at("8778", "/"), map[string]any{"versions": []any{apiversiontest.PlacementVersion(rel.Placement)}}},
		{"Placement /v1", at("8778", "/v1"), map[string]any{"version": apiversiontest.PlacementVersion(rel.Placement)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, body := get(t, tc.url)
			apiversiontest.AssertDocument(t, rel.Name+" "+tc.name, body, tc.want)
		})
	}

	t.Run("Compute headers", func(t *testing.T) {
		resp, _ := get(t, at("8774", "/v2.1"))
		require.Equal(t, "compute "+rel.Compute.Max.String(), resp.Header.Get("OpenStack-API-Version"))
		require.Equal(t, "compute "+rel.Compute.Min.String(), resp.Header.Get("OpenStack-API-Minimum-Version"))
	})
}

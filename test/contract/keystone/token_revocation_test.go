package keystone_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"testing"

	"github.com/cobaltcore-dev/lightstack/internal/apiversion"
	"github.com/gophercloud/gophercloud"
	"github.com/stretchr/testify/require"
)

// SPEC-037 US1 against the running stack: tokens carry audit_ids, and DELETE /v3/auth/tokens revokes
// the chain under actual (unless ?cascade=false) and the one token under previous. The expectation is
// read from the entry LIGHTSTACK_API_VERSION selects; CI runs the job once per value, with the stack
// started on the same value.

// issueToken posts an auth body and returns the token and its audit_ids.
func issueToken(t *testing.T, client *gophercloud.ServiceClient, auth map[string]any) (string, []string) {
	t.Helper()
	body, err := json.Marshal(map[string]any{"auth": auth})
	require.NoError(t, err)
	resp, err := http.Post(client.ServiceURL("auth", "tokens"), "application/json", bytes.NewReader(body))
	require.NoError(t, err)
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	require.Equalf(t, http.StatusCreated, resp.StatusCode, "issue token: %s", b)
	var tb struct {
		Token struct {
			AuditIDs []string `json:"audit_ids"`
		} `json:"token"`
	}
	require.NoError(t, json.Unmarshal(b, &tb))
	tok := resp.Header.Get("X-Subject-Token")
	require.NotEmpty(t, tok)
	return tok, tb.Token.AuditIDs
}

// passwordIdentity is an unscoped password auth for the user name in domain, a {"id": …} or
// {"name": …} reference.
func passwordIdentity(name string, domain map[string]any, password string) map[string]any {
	return map[string]any{"identity": map[string]any{"methods": []string{"password"}, "password": map[string]any{
		"user": map[string]any{"name": name, "domain": domain, "password": password}}}}
}

// passwordAuth is an unscoped password auth for the configured user.
func passwordAuth() map[string]any {
	return passwordIdentity(getEnvOrDefault("OS_USERNAME", "admin"),
		map[string]any{"name": getEnvOrDefault("OS_USER_DOMAIN_NAME", "Default")}, getEnvOrDefault("OS_PASSWORD", "secret"))
}

// tokenAuth is an auth with the token method from parent.
func tokenAuth(parent string) map[string]any {
	return map[string]any{"identity": map[string]any{"methods": []string{"token"},
		"token": map[string]any{"id": parent}}}
}

// tokenCode validates tok as its own caller and subject: 200 while it is valid, 401 once refused.
func tokenCode(t *testing.T, client *gophercloud.ServiceClient, tok string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, client.ServiceURL("auth", "tokens"), nil)
	require.NoError(t, err)
	req.Header.Set("X-Auth-Token", tok)
	req.Header.Set("X-Subject-Token", tok)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	return resp.StatusCode
}

// revokeToken is DELETE /v3/auth/tokens for tok, with query appended verbatim.
func revokeToken(t *testing.T, client *gophercloud.ServiceClient, tok, query string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodDelete, client.ServiceURL("auth", "tokens")+query, nil)
	require.NoError(t, err)
	req.Header.Set("X-Auth-Token", client.TokenID)
	req.Header.Set("X-Subject-Token", tok)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	return resp.StatusCode
}

func TestKeystoneTokenRevocationCascade_Contract(t *testing.T) {
	skipIfLightstackNotRunning(t)
	rel, err := apiversion.Select(os.Getenv("LIGHTSTACK_API_VERSION"))
	require.NoError(t, err)
	client := setupClient(t)

	chain := func(t *testing.T) (a, b, c string) {
		t.Helper()
		a, aIDs := issueToken(t, client, passwordAuth())
		b, bIDs := issueToken(t, client, tokenAuth(a))
		c, cIDs := issueToken(t, client, tokenAuth(b))
		require.Len(t, aIDs, 1, "A's audit_ids: its own")
		require.Len(t, bIDs, 2, "B's audit_ids: its own, then the root")
		require.Len(t, cIDs, 2, "C's audit_ids: its own, then the root")
		require.Equal(t, aIDs[0], bIDs[1], "B's root is A")
		require.Equal(t, aIDs[0], cIDs[1], "C's root is A, not B")
		return a, b, c
	}
	codes := func(toks ...string) []int {
		out := make([]int, len(toks))
		for i, tok := range toks {
			out[i] = tokenCode(t, client, tok)
		}
		return out
	}
	const valid, refused = http.StatusOK, http.StatusUnauthorized

	t.Run("revoke the root", func(t *testing.T) {
		a, b, c := chain(t)
		require.Equal(t, http.StatusNoContent, revokeToken(t, client, a, ""))
		want := []int{refused, valid, valid}
		if rel.Identity.CascadeRevocation {
			want = []int{refused, refused, refused}
		}
		require.Equal(t, want, codes(a, b, c), "A, B, C after revoking A")
	})

	t.Run("revoke the root, cascade=false", func(t *testing.T) {
		a, b, c := chain(t)
		require.Equal(t, http.StatusNoContent, revokeToken(t, client, a, "?cascade=false"))
		require.Equal(t, []int{refused, valid, valid}, codes(a, b, c), "A, B, C after revoking A without cascade")
	})

	t.Run("revoke the middle of the chain", func(t *testing.T) {
		a, b, c := chain(t)
		require.Equal(t, http.StatusNoContent, revokeToken(t, client, b, ""))
		require.Equal(t, []int{valid, refused, valid}, codes(a, b, c), "A, B, C after revoking B")
	})

	t.Run("revoke a revoked token", func(t *testing.T) {
		a, _ := issueToken(t, client, passwordAuth())
		require.Equal(t, http.StatusNoContent, revokeToken(t, client, a, ""))
		require.Equal(t, http.StatusNotFound, revokeToken(t, client, a, ""))
	})
}

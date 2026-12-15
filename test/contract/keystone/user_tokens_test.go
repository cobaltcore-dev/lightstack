package keystone_test

import (
	"net/http"
	"os"
	"testing"

	"github.com/cobaltcore-dev/lightstack/internal/apiversion"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// SPEC-037 US3 against the running stack: with actual, DELETE /v3/users/{user_id}/tokens ends every
// session of the user (self or admin, 403 for anyone else); with previous the path does not exist.
// The expectation is read from the entry LIGHTSTACK_API_VERSION selects.
func TestKeystoneRevokeUserTokens_Contract(t *testing.T) {
	skipIfLightstackNotRunning(t)
	rel, err := apiversion.Select(os.Getenv("LIGHTSTACK_API_VERSION"))
	require.NoError(t, err)
	client := setupClient(t)

	const projectID = "00000000-0000-0000-0000-000000000002" // the seeded default project
	name, password := "spec037-ct-"+uuid.NewString()[:8], "Spec037-"+uuid.NewString()[:8]
	userID, first := createMemberUser(t, client, projectID, name, password)
	defer deleteUser(t, client, userID)
	userAuth := passwordIdentity(name, map[string]any{"name": "Default"}, password)
	second, _ := issueToken(t, client, userAuth)
	path := client.ServiceURL("users", userID, "tokens")

	if !rel.Identity.UserTokens {
		code, b := doJSON(t, http.MethodDelete, path, first, nil)
		require.Equalf(t, http.StatusNotFound, code, "previous: the path does not exist: %s", b)
		require.Equal(t, http.StatusOK, tokenCode(t, client, first), "first token after the call under previous")
		require.Equal(t, http.StatusOK, tokenCode(t, client, second), "second token after the call under previous")
		return
	}

	// Another user may not end the user's sessions; GET is not a method of the path; no token is 401.
	code, b := doJSON(t, http.MethodDelete, client.ServiceURL("users", "00000000-0000-0000-0000-000000000001", "tokens"), first, nil)
	require.Equalf(t, http.StatusForbidden, code, "a member for the admin: %s", b)
	code, _ = doJSON(t, http.MethodGet, path, first, nil)
	require.Equal(t, http.StatusMethodNotAllowed, code, "GET on the path")
	code, _ = doJSON(t, http.MethodDelete, path, "", nil)
	require.Equal(t, http.StatusUnauthorized, code, "no token")

	// The user ends all their sessions, the caller's own included; a later login works.
	code, b = doJSON(t, http.MethodDelete, path, first, nil)
	require.Equalf(t, http.StatusNoContent, code, "self: %s", b)
	require.Equal(t, http.StatusUnauthorized, tokenCode(t, client, first), "the caller's own token")
	require.Equal(t, http.StatusUnauthorized, tokenCode(t, client, second), "the user's other token")
	third, _ := issueToken(t, client, userAuth)
	require.Equal(t, http.StatusOK, tokenCode(t, client, third), "a token issued after the call")

	// An administrator may end them too.
	code, b = doJSON(t, http.MethodDelete, path, client.TokenID, nil)
	require.Equalf(t, http.StatusNoContent, code, "admin: %s", b)
	require.Equal(t, http.StatusUnauthorized, tokenCode(t, client, third), "the user's token after the admin's call")
	require.Equal(t, http.StatusOK, tokenCode(t, client, client.TokenID), "the admin's own token")
}

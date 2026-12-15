package keystone

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/cobaltcore-dev/lightstack/internal/database/dbtest"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// SPEC-037 US3, FR-007–FR-009: with actual, DELETE /v3/users/{user_id}/tokens revokes every token the
// user holds, issued up to the call; self or admin, 403 before 404. With previous the path does not
// exist.

// seedPasswordUser installs an enabled user in the default domain who can authenticate with password.
func seedPasswordUser(t *testing.T, authSvc *AuthService) (id, name, password string) {
	t.Helper()
	id, password = uuid.NewString(), "Spec037-"+uuid.NewString()[:8]
	name = "spec037-ut-" + id[:8]
	hash, err := authSvc.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	cleanupIdentityRow(t, "users", id)
	mustExecIdentity(t, `INSERT INTO users (id, name, password_hash, enabled, domain_id) VALUES ($1, $2, $3, true, $4)`,
		id, name, string(hash), defaultDomainID)
	return id, name, password
}

// issueUserToken issues an unscoped password token for a seeded user.
func issueUserToken(t *testing.T, r *gin.Engine, name, password string) string {
	t.Helper()
	tok, _ := issue(t, r, fmt.Sprintf(`{"auth":{"identity":{"methods":["password"],"password":{"user":`+
		`{"name":%q,"domain":{"name":"Default"},"password":%q}}},"scope":"unscoped"}}`, name, password))
	return tok
}

// userTokensCall sends method /v3/users/{target}/tokens as caller (admin when admin is set).
func userTokensCall(r *gin.Engine, method, target, caller string, admin bool) int {
	req := httptest.NewRequest(method, "/v3/users/"+target+"/tokens", nil)
	req.Header.Set("X-Test-User", caller)
	if admin {
		req.Header.Set("X-Test-Roles", "admin")
	} else {
		req.Header.Set("X-Test-Roles", "member")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w.Code
}

// userEvents counts the user events written for userID.
func userEvents(t *testing.T, userID string) int {
	t.Helper()
	var n int
	if err := testPool.QueryRow(context.Background(),
		"SELECT COUNT(*) FROM token_revocation_events WHERE user_id = $1", userID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRevokeUserTokensSelf(t *testing.T) {
	requireIdentityDB(t)
	authSvc := newTokenAuthService()
	r := newTokenRouter(testRelease, authSvc)
	id, name, password := seedPasswordUser(t, authSvc)
	first, second := issueUserToken(t, r, name, password), issueUserToken(t, r, name, password)

	if code := userTokensCall(r, http.MethodDelete, id, id, false); code != http.StatusNoContent {
		t.Fatalf("self: code=%d; want 204", code)
	}
	for label, tok := range map[string]string{"first": first, "second (the caller's own)": second} {
		if code, _ := validate(r, tok); code != http.StatusUnauthorized {
			t.Errorf("%s token after ending all sessions: code=%d; want 401", label, code)
		}
	}
	// Issued after the call returned — within the same second as the revocation, very likely.
	if code, _ := validate(r, issueUserToken(t, r, name, password)); code != http.StatusOK {
		t.Errorf("a token issued after the call: code=%d; want 200", code)
	}
	// On another node too.
	other := newTokenRouter(testRelease, newTokenAuthService())
	if code, _ := validate(other, first); code != http.StatusUnauthorized {
		t.Errorf("first token on another node: code=%d; want 401", code)
	}
}

func TestRevokeUserTokensAdmin(t *testing.T) {
	requireIdentityDB(t)
	resetAdmin(t)
	authSvc := newTokenAuthService()
	r := newTokenRouter(testRelease, authSvc)
	id, name, password := seedPasswordUser(t, authSvc)
	userTok := issueUserToken(t, r, name, password)
	adminTok, _ := issuePassword(t, r)

	if code := userTokensCall(r, http.MethodDelete, id, rgwCompatSeededAdminID, true); code != http.StatusNoContent {
		t.Fatalf("admin for another user: code=%d; want 204", code)
	}
	if code, _ := validate(r, userTok); code != http.StatusUnauthorized {
		t.Errorf("the user's token: code=%d; want 401", code)
	}
	if code, _ := validate(r, adminTok); code != http.StatusOK {
		t.Errorf("the admin's own token: code=%d; want 200", code)
	}
}

// Authorization before existence, as upstream's UserTokensResource.delete: a non-admin naming another
// id gets 403 whether that user exists or not; an admin gets 404 for a user that does not exist.
func TestRevokeUserTokensAuthorizationBeforeExistence(t *testing.T) {
	requireIdentityDB(t)
	authSvc := newTokenAuthService()
	r := newTokenRouter(testRelease, authSvc)
	id, name, password := seedPasswordUser(t, authSvc)
	tok := issueUserToken(t, r, name, password)
	stranger, missing := uuid.NewString(), uuid.NewString()

	for label, target := range map[string]string{"an existing user": id, "a user that does not exist": missing} {
		if code := userTokensCall(r, http.MethodDelete, target, stranger, false); code != http.StatusForbidden {
			t.Errorf("non-admin for %s: code=%d; want 403", label, code)
		}
	}
	if n := userEvents(t, id); n != 0 {
		t.Errorf("%d user events written by refused calls; want none", n)
	}
	if code, _ := validate(r, tok); code != http.StatusOK {
		t.Errorf("the user's token after refused calls: code=%d; want 200", code)
	}
	if code := userTokensCall(r, http.MethodDelete, missing, rgwCompatSeededAdminID, true); code != http.StatusNotFound {
		t.Errorf("admin for a user that does not exist: code=%d; want 404", code)
	}
	if code := userTokensCall(r, http.MethodDelete, "not-a-uuid", rgwCompatSeededAdminID, true); code != http.StatusNotFound {
		t.Errorf("admin for a malformed id: code=%d; want 404", code)
	}
	if n := userEvents(t, missing); n != 0 {
		t.Errorf("%d user events written for a user that does not exist; want none", n)
	}
	if code := userTokensCall(r, http.MethodGet, id, id, false); code != http.StatusMethodNotAllowed {
		t.Errorf("GET on the path: code=%d; want 405", code)
	}
}

// A failing user lookup answers as every identity existence check does (500), and writes nothing.
func TestRevokeUserTokensLookupFailure(t *testing.T) {
	requireIdentityDB(t)
	r := newTokenRouter(testRelease, newTokenAuthService())
	id := uuid.NewString()
	release := dbtest.Unavailable(t, testPool, "users")
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, http.MethodDelete, "/v3/users/"+id+"/tokens", nil)
	req.Header.Set("X-Test-User", rgwCompatSeededAdminID)
	req.Header.Set("X-Test-Roles", "admin")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	release()
	if w.Code != http.StatusInternalServerError {
		t.Errorf("users unavailable: code=%d; want 500", w.Code)
	}
	if n := userEvents(t, id); n != 0 {
		t.Errorf("%d user events written after a failed lookup; want none", n)
	}
}

// Gazpacho has no such path: previous answers it as one the release does not have.
func TestRevokeUserTokensAbsentInPrevious(t *testing.T) {
	requireIdentityDB(t)
	authSvc := newTokenAuthService()
	r := newTokenRouter(previousRelease(t), authSvc)
	id, name, password := seedPasswordUser(t, authSvc)
	tok := issueUserToken(t, r, name, password)

	for _, method := range []string{http.MethodDelete, http.MethodGet} {
		if code := userTokensCall(r, method, id, id, false); code != http.StatusNotFound {
			t.Errorf("%s under previous: code=%d; want 404", method, code)
		}
	}
	if n := userEvents(t, id); n != 0 {
		t.Errorf("%d user events written under previous; want none", n)
	}
	if code, _ := validate(r, tok); code != http.StatusOK {
		t.Errorf("the user's token under previous: code=%d; want 200", code)
	}
}

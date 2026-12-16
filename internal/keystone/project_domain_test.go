package keystone

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/cobaltcore-dev/lightstack/internal/common"
	"github.com/cobaltcore-dev/lightstack/internal/database/dbtest"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

func TestValidateTokenRejectsDisabledProjectDomain(t *testing.T) {
	requireDB(t)
	domainID, projectID := uuid.NewString(), uuid.NewString()
	t.Cleanup(func() {
		dbtest.DeleteProject(t, testPool, projectID)
		if _, err := testPool.Exec(context.Background(), "DELETE FROM domains WHERE id = $1", domainID); err != nil {
			t.Error(err)
		}
	})
	if _, err := testPool.Exec(t.Context(),
		"INSERT INTO domains (id, name, enabled) VALUES ($1, $2, true)",
		domainID, "token-domain-"+domainID[:8]); err != nil {
		t.Fatal(err)
	}
	if _, err := testPool.Exec(t.Context(),
		"INSERT INTO projects (id, name, description, domain_id, enabled) VALUES ($1, $2, '', $3, true)",
		projectID, "token-project-"+projectID[:8], domainID); err != nil {
		t.Fatal(err)
	}
	if tag, err := testPool.Exec(t.Context(),
		"INSERT INTO role_assignments (user_id, project_id, role_id) VALUES ($1, $2, $3)",
		rgwCompatSeededAdminID, projectID, rgwCompatMemberRoleID); err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("grant project membership: %v", err)
	}
	auth := NewAuthService(testPool, rgwCompatTestSecret, time.Hour)
	token := mintTestToken(t, &TokenClaims{
		UserID: rgwCompatSeededAdminID, UserName: "admin", ProjectID: projectID, Roles: []string{"member"},
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt: jwt.NewNumericDate(time.Now()), ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	})
	router := gin.New()
	router.GET("/v3/auth/tokens", NewService(testPool, testRelease, auth).ValidateToken)
	identityRouter := newIdentityTestRouter()
	for _, tc := range []struct {
		name    string
		patch   string
		enabled bool
		want    int
	}{
		{"enabled", "", true, http.StatusOK},
		{"disabled", `{"domain":{"enabled":false}}`, false, http.StatusUnauthorized},
		{"re-enabled", `{"domain":{"enabled":true}}`, true, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.patch != "" {
				code, body := doReqBody(identityRouter, http.MethodPatch, "/v3/domains/"+domainID, tc.patch, adminHdr)
				if code != http.StatusOK {
					t.Fatalf("PATCH domain: %d %s", code, body)
				}
			}
			var projectEnabled, domainEnabled bool
			if err := testPool.QueryRow(t.Context(),
				"SELECT p.enabled, d.enabled FROM projects p JOIN domains d ON d.id = p.domain_id WHERE p.id = $1",
				projectID).Scan(&projectEnabled, &domainEnabled); err != nil || !projectEnabled || domainEnabled != tc.enabled {
				t.Fatalf("unexpected fixture state: project enabled=%t domain enabled=%t error=%v", projectEnabled, domainEnabled, err)
			}
			_, err := auth.ValidateTokenContext(t.Context(), token)
			if tc.want == http.StatusOK {
				if err != nil {
					t.Errorf("validate live domain token: %v", err)
				}
			} else {
				var refusal *common.OpenStackError
				if !errors.As(err, &refusal) || refusal.StatusCode != tc.want {
					t.Errorf("validate disabled domain token: %v; want %d", err, tc.want)
				}
			}
			if code, body := doReq(router, http.MethodGet, "/v3/auth/tokens", map[string]string{"X-Subject-Token": token}); code != tc.want {
				t.Errorf("GET /v3/auth/tokens: %d %s; want %d", code, body, tc.want)
			}
		})
	}
	// Nullable enabled columns retain the existing default-to-enabled behavior.
	if _, err := testPool.Exec(t.Context(), "UPDATE domains SET enabled = NULL WHERE id = $1", domainID); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.ValidateTokenContext(t.Context(), token); err != nil {
		t.Errorf("validate token with nullable domain enabled: %v", err)
	}
}

func TestValidateTokenAllowsLegacyProjectWithoutDomain(t *testing.T) {
	requireDB(t)
	projectID := uuid.NewString()
	t.Cleanup(func() { dbtest.DeleteProject(t, testPool, projectID) })
	if _, err := testPool.Exec(t.Context(),
		"INSERT INTO projects (id, name, domain_id, enabled) VALUES ($1, $2, NULL, NULL)",
		projectID, "token-legacy-project-"+projectID[:8]); err != nil {
		t.Fatal(err)
	}
	auth := NewAuthService(testPool, rgwCompatTestSecret, time.Hour)
	token := mintTestToken(t, &TokenClaims{
		UserID: rgwCompatSeededAdminID, ProjectID: projectID,
		RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))},
	})
	if _, err := auth.ValidateTokenContext(t.Context(), token); err != nil {
		t.Errorf("validate legacy project token: %v", err)
	}
}

func TestValidateTokenProjectDomainLookupFailureIsUnavailable(t *testing.T) {
	requireDB(t)
	auth := NewAuthService(testPool, rgwCompatTestSecret, time.Hour)
	token := mintTestToken(t, &TokenClaims{
		UserID: rgwCompatSeededAdminID, ProjectID: "00000000-0000-0000-0000-000000000002",
		RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))},
	})
	release := dbtest.Unavailable(t, testPool, "domains")
	defer release()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, err := auth.ValidateTokenContext(ctx, token)
	var refusal *common.OpenStackError
	if !errors.As(err, &refusal) || refusal.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("validate token with unavailable domains: %v; want 503", err)
	}
}

// TestIssueTokenRejectsDisabledProjectDomain: issuing a token scoped to a project whose domain is
// disabled is refused on both issue paths, as upstream's _lookup_project refuses it, so issue and
// validation agree on what a live scope is.
func TestIssueTokenRejectsDisabledProjectDomain(t *testing.T) {
	requireDB(t)
	domainID, projectID, userID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	domainName, userName := "issue-domain-"+domainID[:8], "issue-user-"+userID[:8]
	t.Cleanup(func() {
		dbtest.DeleteProject(t, testPool, projectID)
		if _, err := testPool.Exec(context.Background(), "DELETE FROM users WHERE id = $1", userID); err != nil {
			t.Error(err)
		}
		if _, err := testPool.Exec(context.Background(), "DELETE FROM domains WHERE id = $1", domainID); err != nil {
			t.Error(err)
		}
	})
	hash, err := bcrypt.GenerateFromPassword([]byte("secret"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []struct {
		stmt string
		args []any
	}{
		{"INSERT INTO domains (id, name, enabled) VALUES ($1, $2, true)", []any{domainID, domainName}},
		{"INSERT INTO users (id, name, password_hash, enabled, domain_id) VALUES ($1, $2, $3, true, $4)",
			[]any{userID, userName, string(hash), domainID}},
		{"INSERT INTO projects (id, name, description, domain_id, enabled) VALUES ($1, $2, '', $3, true)",
			[]any{projectID, "issue-project-" + projectID[:8], domainID}},
		{"INSERT INTO role_assignments (user_id, project_id, role_id) VALUES ($1, $2, $3)",
			[]any{userID, projectID, rgwCompatMemberRoleID}},
	} {
		if _, err := testPool.Exec(t.Context(), f.stmt, f.args...); err != nil {
			t.Fatalf("%s: %v", f.stmt, err)
		}
	}
	r := newRGWCompatRouter(false)
	password := func(scope string) string {
		return fmt.Sprintf(`{"auth":{"identity":{"methods":["password"],"password":{"user":{"name":%q,"domain":{"name":%q},"password":"secret"}}},%s}}`,
			userName, domainName, scope)
	}
	projectScope := fmt.Sprintf(`"scope":{"project":{"id":%q}}`, projectID)
	for _, tc := range []struct {
		name    string
		enabled bool
		want    int
	}{
		{"enabled", true, http.StatusCreated},
		{"disabled", false, http.StatusUnauthorized},
		{"re-enabled", true, http.StatusCreated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := testPool.Exec(t.Context(), "UPDATE domains SET enabled = $1 WHERE id = $2", tc.enabled, domainID); err != nil {
				t.Fatal(err)
			}
			if w := postTokens(t, r, password(projectScope)); w.Code != tc.want {
				t.Errorf("password, project scope: %d %s; want %d", w.Code, w.Body.String(), tc.want)
			}
			// The token path re-scopes an unscoped token, which carries no project to refuse.
			unscoped := postTokens(t, r, password(`"scope":"unscoped"`))
			if unscoped.Code != http.StatusCreated {
				t.Fatalf("password, unscoped: %d %s", unscoped.Code, unscoped.Body.String())
			}
			if w := postTokens(t, r, tokenAuthBody(unscoped.Header().Get("X-Subject-Token"), projectID)); w.Code != tc.want {
				t.Errorf("token, project scope: %d %s; want %d", w.Code, w.Body.String(), tc.want)
			}
		})
	}
}

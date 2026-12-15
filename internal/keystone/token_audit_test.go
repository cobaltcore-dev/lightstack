package keystone

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cobaltcore-dev/lightstack/internal/apiversion"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

// SPEC-037 US1 / FR-002, FR-003: every token carries an audit chain — its own audit id, and for a
// token issued with the `token` method also its chain's root — and every token body renders it as
// upstream's `audit_ids`. The helpers here are shared by the revocation and user-token tests.

// previousRelease is the entry api_version "previous" selects; testRelease is "actual".
func previousRelease(t *testing.T) apiversion.Release {
	t.Helper()
	r, err := apiversion.Select(apiversion.Previous)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// bothReleases names the two entries every per-release test runs against.
func bothReleases(t *testing.T) map[string]apiversion.Release {
	return map[string]apiversion.Release{apiversion.Actual: testRelease, apiversion.Previous: previousRelease(t)}
}

// newTokenAuthService is a real AuthService over the test pool, signing with the package's test
// secret; a second call over the same pool stands in for a second node.
func newTokenAuthService() *AuthService {
	return NewAuthService(testPool, rgwCompatTestSecret, time.Hour)
}

// newTokenRouter wires release's routes behind authSvc, with the stub auth middleware the other
// identity tests use (X-Test-Roles, X-Test-User) and 405s on as cmd/lightstack enables them.
func newTokenRouter(release apiversion.Release, authSvc *AuthService) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.HandleMethodNotAllowed = true
	NewService(testPool, release, authSvc).RegisterRoutes(&r.RouterGroup, func(c *gin.Context) {
		if roles := c.GetHeader("X-Test-Roles"); roles != "" {
			c.Set("roles", strings.Split(roles, ","))
		}
		if uid := c.GetHeader("X-Test-User"); uid != "" {
			c.Set("user_id", uid)
		}
		c.Next()
	})
	return r
}

// auditBody is the part of a token body these tests read.
type auditBody struct {
	Token struct {
		AuditIDs []string `json:"audit_ids"`
		Methods  []string `json:"methods"`
		User     struct {
			ID string `json:"id"`
		} `json:"user"`
	} `json:"token"`
}

// issue posts an auth body and returns the token and its body; it fails the test unless 201.
func issue(t *testing.T, r *gin.Engine, body string) (string, auditBody) {
	t.Helper()
	w := postTokens(t, r, body)
	if w.Code != http.StatusCreated {
		t.Fatalf("issue: code=%d body=%s; want 201", w.Code, w.Body.String())
	}
	var b auditBody
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatalf("decode issue body: %v (%s)", err, w.Body.String())
	}
	return w.Header().Get("X-Subject-Token"), b
}

// issuePassword issues an unscoped password token for the seeded admin.
func issuePassword(t *testing.T, r *gin.Engine) (string, auditBody) {
	t.Helper()
	return issue(t, r, passwordAuthBody(""))
}

// issueFrom issues an unscoped token with the `token` method from parent.
func issueFrom(t *testing.T, r *gin.Engine, parent string) (string, auditBody) {
	t.Helper()
	return issue(t, r, tokenAuthBody(parent, ""))
}

// validate is GET /v3/auth/tokens for tok; it returns the status and the body.
func validate(r *gin.Engine, tok string) (int, auditBody) {
	req := httptest.NewRequest(http.MethodGet, "/v3/auth/tokens", nil)
	req.Header.Set("X-Subject-Token", tok)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var b auditBody
	_ = json.Unmarshal(w.Body.Bytes(), &b)
	return w.Code, b
}

// claimsOf parses tok's claims without validating anything, to read what was signed.
func claimsOf(t *testing.T, tok string) *TokenClaims {
	t.Helper()
	c := &TokenClaims{}
	if _, _, err := jwt.NewParser().ParseUnverified(tok, c); err != nil {
		t.Fatalf("parse token: %v", err)
	}
	return c
}

// assertAuditID fails unless id has upstream's random_urlsafe_str form: 16 random bytes, unpadded
// base64url, 22 characters.
func assertAuditID(t *testing.T, id string) {
	t.Helper()
	if len(id) != 22 {
		t.Errorf("audit id %q: %d characters; want 22", id, len(id))
	}
	if b, err := base64.RawURLEncoding.DecodeString(id); err != nil || len(b) != 16 {
		t.Errorf("audit id %q: not 16 bytes of unpadded base64url (%v)", id, err)
	}
}

func TestTokenAuditChain(t *testing.T) {
	requireDB(t)
	resetAdmin(t)
	for name, rel := range bothReleases(t) {
		t.Run(name, func(t *testing.T) {
			r := newTokenRouter(rel, newTokenAuthService())

			before := time.Now()
			a, aBody := issuePassword(t, r)
			after := time.Now()
			ac := claimsOf(t, a)
			if len(ac.AuditIDs) != 1 {
				t.Fatalf("password token audit_ids = %v; want one, its own", ac.AuditIDs)
			}
			assertAuditID(t, ac.AuditIDs[0])
			if ac.IssuedAtMicros < before.UnixMicro() || ac.IssuedAtMicros > after.UnixMicro() {
				t.Errorf("iat_us = %d; want within [%d, %d]", ac.IssuedAtMicros, before.UnixMicro(), after.UnixMicro())
			}
			if ac.IssuedAt == nil || ac.IssuedAt.Unix() != ac.IssuedAtMicros/1_000_000 {
				t.Errorf("iat = %v, iat_us = %d; iat must be iat_us truncated to the second", ac.IssuedAt, ac.IssuedAtMicros)
			}
			if !slices.Equal(aBody.Token.AuditIDs, ac.AuditIDs) {
				t.Errorf("issue body audit_ids = %v; want the claim's %v", aBody.Token.AuditIDs, ac.AuditIDs)
			}

			a2, _ := issuePassword(t, r)
			if claimsOf(t, a2).AuditIDs[0] == ac.AuditIDs[0] {
				t.Error("two password tokens share an audit id; each must have its own")
			}

			// B from A: [own, A's own]. C from B: [own, A's own] — the root is carried, not the parent.
			b, bBody := issueFrom(t, r, a)
			bc := claimsOf(t, b)
			if len(bc.AuditIDs) != 2 || bc.AuditIDs[1] != ac.AuditIDs[0] || bc.AuditIDs[0] == ac.AuditIDs[0] {
				t.Fatalf("B audit_ids = %v; want [own, %s]", bc.AuditIDs, ac.AuditIDs[0])
			}
			assertAuditID(t, bc.AuditIDs[0])
			if !slices.Equal(bBody.Token.AuditIDs, bc.AuditIDs) {
				t.Errorf("B issue body audit_ids = %v; want %v", bBody.Token.AuditIDs, bc.AuditIDs)
			}
			c, _ := issueFrom(t, r, b)
			cc := claimsOf(t, c)
			if len(cc.AuditIDs) != 2 || cc.AuditIDs[1] != ac.AuditIDs[0] || cc.AuditIDs[0] == bc.AuditIDs[0] {
				t.Fatalf("C audit_ids = %v; want [own, %s] (A's, the chain's root)", cc.AuditIDs, ac.AuditIDs[0])
			}

			// GET /v3/auth/tokens renders the same lists.
			for label, tok := range map[string]string{"A": a, "B": b, "C": c} {
				code, body := validate(r, tok)
				if code != http.StatusOK {
					t.Fatalf("validate %s: code=%d; want 200", label, code)
				}
				if want := claimsOf(t, tok).AuditIDs; !slices.Equal(body.Token.AuditIDs, want) {
					t.Errorf("validate %s: audit_ids = %v; want %v", label, body.Token.AuditIDs, want)
				}
			}
		})
	}
}

// A token without an audit chain cannot be revoked, so it is not a valid token (R1). Lightstack
// never issues one; these are signed by hand, bypassing mintTestToken's defaults on purpose.
func TestTokenWithoutAuditChainRefused(t *testing.T) {
	authSvc := NewAuthService(nil, rgwCompatTestSecret, time.Hour)
	now := time.Now()
	for label, claims := range map[string]*TokenClaims{
		"no audit_ids": {UserID: rgwCompatSeededAdminID, IssuedAtMicros: now.UnixMicro()},
		"no iat_us":    {UserID: rgwCompatSeededAdminID, AuditIDs: []string{newAuditID()}},
	} {
		t.Run(label, func(t *testing.T) {
			claims.RegisteredClaims = jwt.RegisteredClaims{
				IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(time.Hour)),
			}
			tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(rgwCompatTestSecret))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := authSvc.ValidateTokenContext(t.Context(), tok); err == nil {
				t.Fatal("a token without its audit chain validated; want 401")
			} else if !strings.Contains(err.Error(), "invalid token") {
				t.Errorf("error = %v; want 401 invalid token", err)
			}
		})
	}
}

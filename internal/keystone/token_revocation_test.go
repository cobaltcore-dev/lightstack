package keystone

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/cobaltcore-dev/lightstack/internal/common"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// SPEC-037 R3, R4: revocation is by event — a token (its own audit id), a chain (its root) or a user —
// in one table every node reads on every validation.

// mintAt signs a token for userID with an explicit issue instant and audit chain.
func mintAt(t *testing.T, userID string, issuedAt time.Time, auditIDs ...string) (string, *TokenClaims) {
	t.Helper()
	if len(auditIDs) == 0 {
		auditIDs = []string{newAuditID()}
	}
	c := &TokenClaims{
		UserID:         userID,
		AuditIDs:       auditIDs,
		IssuedAtMicros: issuedAt.UnixMicro(),
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(issuedAt),
			ExpiresAt: jwt.NewNumericDate(issuedAt.Add(time.Hour)),
		},
	}
	return mintTestToken(t, c), c
}

// assertRefused requires the revocation refusal itself, so a failing revocation query (503) does not
// pass for a revoked token.
func assertRefused(t *testing.T, s *AuthService, label, tok string) {
	t.Helper()
	_, err := s.ValidateTokenContext(context.Background(), tok)
	var refusal *common.OpenStackError
	if !errors.As(err, &refusal) || refusal.StatusCode != http.StatusUnauthorized || refusal.Message != "token has been revoked" {
		t.Errorf("%s: %v; want 401 token has been revoked", label, err)
	}
}

func assertValid(t *testing.T, s *AuthService, label, tok string) {
	t.Helper()
	if _, err := s.ValidateTokenContext(context.Background(), tok); err != nil {
		t.Errorf("%s: refused (%v); want valid", label, err)
	}
}

func TestRevokeTokenEvent(t *testing.T) {
	requireDB(t)
	s := newTokenAuthService()
	user := uuid.NewString()
	tok, c := mintAt(t, user, time.Now())
	other, _ := mintAt(t, user, time.Now())

	if err := s.revoke(context.Background(), revocationEvent{AuditID: c.AuditIDs[0]}); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	assertRefused(t, s, "the revoked token", tok)
	assertValid(t, s, "another token of the same user", other)
}

// A token event matches by audit id alone: the token's iat_us comes from the clock of the node that
// issued it, the event's instant from the node that revoked it, and a skew between them must not leave
// a revoked token valid (R3).
func TestRevokeTokenEventIgnoresClockSkew(t *testing.T) {
	requireDB(t)
	s := newTokenAuthService()
	tok, c := mintAt(t, uuid.NewString(), time.Now().Add(5*time.Second)) // the issuing node runs ahead
	if err := s.revoke(context.Background(), revocationEvent{AuditID: c.AuditIDs[0]}); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	assertRefused(t, s, "a token issued on a node whose clock runs 5 s ahead", tok)
}

// A user event covers the user's tokens issued up to the revocation and none issued after it, also
// within the same second (FR-007, Edge Cases).
func TestRevokeUserEventByInstant(t *testing.T) {
	requireDB(t)
	s := newTokenAuthService()
	user := uuid.NewString()
	before, _ := mintAt(t, user, time.Now())
	if err := s.revoke(context.Background(), revocationEvent{UserID: user}); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	after, _ := mintAt(t, user, time.Now())
	someoneElse, _ := mintAt(t, uuid.NewString(), time.Now().Add(-time.Second))

	assertRefused(t, s, "the user's token issued before the revocation", before)
	assertValid(t, s, "the user's token issued after it", after)
	assertValid(t, s, "another user's token", someoneElse)
}

// A chain event covers every token whose root is the revoked id, the root itself included, issued up
// to the revocation (R3).
func TestRevokeChainEvent(t *testing.T) {
	requireDB(t)
	s := newTokenAuthService()
	user := uuid.NewString()
	root := newAuditID()
	a, _ := mintAt(t, user, time.Now(), root)
	b, _ := mintAt(t, user, time.Now(), newAuditID(), root)
	unrelated, _ := mintAt(t, user, time.Now())
	if err := s.revoke(context.Background(), revocationEvent{AuditChainID: root}); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	assertRefused(t, s, "the root", a)
	assertRefused(t, s, "a token rooted at it", b)
	assertValid(t, s, "a token of another chain", unrelated)
	later, _ := mintAt(t, user, time.Now(), newAuditID(), root)
	assertValid(t, s, "a token of the chain issued after the revocation", later)
}

// Every row is kept until every token it can cover has expired: revoked_at + token_ttl + 1800 s,
// upstream's expiration_buffer (R4). Expired rows are pruned by the next revocation.
func TestRevocationRetentionAndPrune(t *testing.T) {
	requireDB(t)
	s := newTokenAuthService() // token_ttl 1 h
	ctx := context.Background()

	expired := newAuditID()
	if _, err := testPool.Exec(ctx, `INSERT INTO token_revocation_events (audit_id, issued_before_us, expires_at_unix)
		VALUES ($1, 0, 1)`, expired); err != nil {
		t.Fatalf("seed expired row: %v", err)
	}

	id := newAuditID()
	revokedAt := time.Now()
	if err := s.revoke(ctx, revocationEvent{AuditID: id}); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	var expiresAt, issuedBefore int64
	if err := testPool.QueryRow(ctx, `SELECT expires_at_unix, issued_before_us FROM token_revocation_events
		WHERE audit_id = $1`, id).Scan(&expiresAt, &issuedBefore); err != nil {
		t.Fatalf("read the event: %v", err)
	}
	want := revokedAt.Unix() + 3600 + 1800
	if expiresAt < want || expiresAt > want+2 {
		t.Errorf("expires_at_unix = %d; want revoked_at + token_ttl + 1800 = %d", expiresAt, want)
	}
	if d := issuedBefore - revokedAt.UnixMicro(); d < 0 || d > int64(2*time.Second/time.Microsecond) {
		t.Errorf("issued_before_us = %d; want the revocation instant ≈ %d", issuedBefore, revokedAt.UnixMicro())
	}

	var n int
	if err := testPool.QueryRow(ctx, `SELECT COUNT(*) FROM token_revocation_events WHERE audit_id = $1`,
		expired).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Error("an expired event survived the next revocation; want it pruned")
	}
}

// Two AuthService instances over one database stand in for two nodes: a revocation through one is
// refused by the other on its next validation (FR-006).
func TestRevocationSeenByAnotherNode(t *testing.T) {
	requireDB(t)
	nodeA, nodeB := newTokenAuthService(), newTokenAuthService()
	user := uuid.NewString()
	tok, c := mintAt(t, user, time.Now())
	assertValid(t, nodeB, "before the revocation, on node B", tok)
	if err := nodeA.revoke(context.Background(), revocationEvent{AuditID: c.AuditIDs[0]}); err != nil {
		t.Fatalf("revoke on node A: %v", err)
	}
	assertRefused(t, nodeB, "after the revocation on node A, on node B", tok)

	other, _ := mintAt(t, user, time.Now().Add(-time.Second))
	if err := nodeB.revoke(context.Background(), revocationEvent{UserID: user}); err != nil {
		t.Fatalf("user revocation on node B: %v", err)
	}
	assertRefused(t, nodeA, "the user's token after node B's user revocation, on node A", other)
}

// revokeVia is DELETE /v3/auth/tokens for tok, with query appended verbatim ("" for none).
func revokeVia(r *gin.Engine, tok, query string) int {
	req := httptest.NewRequest(http.MethodDelete, "/v3/auth/tokens"+query, nil)
	req.Header.Set("X-Subject-Token", tok)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w.Code
}

// chain issues A (password), B (token method, from A) and C (from B).
func chain(t *testing.T, r *gin.Engine) (a, b, c string) {
	t.Helper()
	a, _ = issuePassword(t, r)
	b, _ = issueFrom(t, r, a)
	c, _ = issueFrom(t, r, b)
	return a, b, c
}

// assertCodes validates each token on r and compares the status codes with want.
func assertCodes(t *testing.T, r *gin.Engine, label string, toks []string, want []int) {
	t.Helper()
	got := make([]int, len(toks))
	for i, tok := range toks {
		got[i], _ = validate(r, tok)
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s: A, B, C validate %v; want %v", label, got, want)
	}
}

const (
	refused = http.StatusUnauthorized
	valid   = http.StatusOK
)

// SPEC-037 US1, FR-004, FR-005: with actual, revoking a token revokes the tokens rooted at it unless
// ?cascade reads false; with previous, the one token, ?cascade unread.
func TestRevokeTokenCascade(t *testing.T) {
	requireDB(t)
	resetAdmin(t)
	actual := newTokenRouter(testRelease, newTokenAuthService())
	previous := newTokenRouter(previousRelease(t), newTokenAuthService())

	cases := []struct {
		label string
		r     *gin.Engine
		query string
		want  []int
	}{
		{"actual, no query", actual, "", []int{refused, refused, refused}},
		{"actual, cascade=true", actual, "?cascade=true", []int{refused, refused, refused}},
		{"actual, cascade=yes", actual, "?cascade=yes", []int{refused, refused, refused}},
		{"actual, cascade=maybe", actual, "?cascade=maybe", []int{refused, refused, refused}},
		{"actual, cascade empty", actual, "?cascade=", []int{refused, refused, refused}},
		{"previous, no query", previous, "", []int{refused, valid, valid}},
		{"previous, cascade=true", previous, "?cascade=true", []int{refused, valid, valid}},
	}
	// upstream's FALSE_STRINGS, any case, surrounding space trimmed
	for _, v := range []string{"false", "F", "no", "N", "off", "0", "%20False%20"} {
		cases = append(cases, struct {
			label string
			r     *gin.Engine
			query string
			want  []int
		}{"actual, cascade=" + v, actual, "?cascade=" + v, []int{refused, valid, valid}})
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			a, b, c := chain(t, tc.r)
			if code := revokeVia(tc.r, a, tc.query); code != http.StatusNoContent {
				t.Fatalf("revoke A: code=%d; want 204", code)
			}
			assertCodes(t, tc.r, "after revoking A", []string{a, b, c}, tc.want)
		})
	}
}

// Revoking a token in the middle of a chain revokes it alone: its descendants name the root, not
// it (upstream's comment in revoke_token: "for middle-of-chain tokens this is a no-op").
func TestRevokeMiddleOfChain(t *testing.T) {
	requireDB(t)
	resetAdmin(t)
	r := newTokenRouter(testRelease, newTokenAuthService())
	a, b, c := chain(t, r)
	if code := revokeVia(r, b, ""); code != http.StatusNoContent {
		t.Fatalf("revoke B: code=%d; want 204", code)
	}
	assertCodes(t, r, "after revoking B with cascade", []string{a, b, c}, []int{valid, refused, valid})
}

// A chain issued under previous is recorded the same way, so a cascade after switching to actual covers
// it (spec Edge Cases).
func TestRevokeCascadeAfterReleaseSwitch(t *testing.T) {
	requireDB(t)
	resetAdmin(t)
	authSvc := newTokenAuthService()
	before := newTokenRouter(previousRelease(t), authSvc)
	after := newTokenRouter(testRelease, authSvc)
	a, b, c := chain(t, before)
	if code := revokeVia(after, a, ""); code != http.StatusNoContent {
		t.Fatalf("revoke A under actual: code=%d; want 204", code)
	}
	assertCodes(t, after, "chain issued under previous, A revoked under actual", []string{a, b, c},
		[]int{refused, refused, refused})
}

// Revocation fails closed: when the event cannot be written, DELETE /v3/auth/tokens and
// DELETE /v3/users/{id}/tokens answer 503 and report no success. An AuthService over no database
// validates the subject (it finds no event) and cannot write one.
func TestRevocationFailsClosed(t *testing.T) {
	requireDB(t)
	resetAdmin(t)
	r := newTokenRouter(testRelease, NewAuthService(nil, rgwCompatTestSecret, time.Hour))
	tok, c := mintAt(t, rgwCompatSeededAdminID, time.Now())
	if code := revokeVia(r, tok, ""); code != http.StatusServiceUnavailable {
		t.Errorf("revoke a token without a store: code=%d; want 503", code)
	}
	if code := userTokensCall(r, http.MethodDelete, c.UserID, c.UserID, false); code != http.StatusServiceUnavailable {
		t.Errorf("end a user's sessions without a store: code=%d; want 503", code)
	}
}

// Revoking a revoked or expired token answers 404 under both values (spec Edge Cases).
func TestRevokeRevokedOrExpiredToken(t *testing.T) {
	requireDB(t)
	resetAdmin(t)
	for name, rel := range bothReleases(t) {
		t.Run(name, func(t *testing.T) {
			r := newTokenRouter(rel, newTokenAuthService())
			a, _ := issuePassword(t, r)
			if code := revokeVia(r, a, ""); code != http.StatusNoContent {
				t.Fatalf("revoke: code=%d; want 204", code)
			}
			if code := revokeVia(r, a, ""); code != http.StatusNotFound {
				t.Errorf("revoke a revoked token: code=%d; want 404", code)
			}
			expired, _ := mintAt(t, rgwCompatSeededAdminID, time.Now().Add(-2*time.Hour))
			if code := revokeVia(r, expired, ""); code != http.StatusNotFound {
				t.Errorf("revoke an expired token: code=%d; want 404", code)
			}
		})
	}
}

// The cascade through one node is refused by another on its next validation (FR-006).
func TestRevokeCascadeSeenByAnotherNode(t *testing.T) {
	requireDB(t)
	resetAdmin(t)
	nodeA := newTokenRouter(testRelease, newTokenAuthService())
	nodeB := newTokenRouter(testRelease, newTokenAuthService())
	a, b, c := chain(t, nodeA)
	if code := revokeVia(nodeA, a, ""); code != http.StatusNoContent {
		t.Fatalf("revoke A on node A: code=%d; want 204", code)
	}
	assertCodes(t, nodeB, "on node B after the cascade on node A", []string{a, b, c}, []int{refused, refused, refused})
}

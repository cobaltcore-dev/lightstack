package common

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cobaltcore-dev/lightstack/internal/database/dbtest"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// TestQuotaTargetProject_ScopesWithoutTouchingTheDatabase covers every branch that
// resolves from the request alone — the bare form, the `default` alias, and any
// non-admin caller. These paths must NOT reach the database: a non-admin naming another
// project is refused with upstream's 403 before anything is looked up, which is what
// keeps the endpoint from being used to probe which projects exist (SPEC-020 FR-002a).
//
// The remaining branch — an admin naming another project — is a DB lookup through
// ResolveProjectRef and is covered end-to-end per service by
// {Nova,Neutron}QuotaTargetMustExist / QuotaTargetResolvesRealProject and cinder's
// TestQuotaTargetMustExist. Reaching the DB here would make this a DB-gated test for
// no extra coverage, so it deliberately asserts only the no-DB branches. Every case
// passes a nil pool, so one that did reach the database would panic on the nil pool it
// is given rather than pass quietly.
func TestQuotaTargetProject_ScopesWithoutTouchingTheDatabase(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const caller = "00000000-0000-0000-0000-000000000002"
	const callerDashFree = "00000000000000000000000000000002"
	const foreign = "11111111-1111-1111-1111-111111111111"

	cases := []struct {
		name       string
		param      string
		roles      []string
		wantID     string
		wantStatus int // 0 = resolves to wantID
		wantWhy    string
	}{
		{
			name: "no id in the path falls back to the caller", param: "", roles: []string{"admin"},
			wantID:  caller,
			wantWhy: "the bare quota-set form means the caller's own project",
		},
		{
			name: "the `default` alias means the caller, even for an admin", param: "default", roles: []string{"admin"},
			wantID:  caller,
			wantWhy: "`default` is Lightstack's alias for the caller's project, not a project named 'default'",
		},
		{
			name: "non-admin naming its own project gets it", param: caller, roles: []string{"member"},
			wantID:  caller,
			wantWhy: "an explicit id that is the caller's own project is allowed",
		},
		{
			name: "non-admin naming its own project dash-free gets it", param: callerDashFree, roles: []string{"member"},
			wantID:  caller,
			wantWhy: "keystone.rgw_compat_tenant_ids puts the dash-free id in token payloads; it is the same project",
		},
		{
			name: "non-admin naming a foreign project is refused", param: foreign, roles: []string{"member"},
			wantStatus: http.StatusForbidden,
			wantWhy:    "upstream's quota policies 403 another project's target, before any lookup",
		},
		{
			name: "caller with no roles at all is refused", param: foreign, roles: nil,
			wantStatus: http.StatusForbidden,
			wantWhy:    "absent roles must not be treated as admin",
		},
		{
			name: "`admin` must match exactly, not by prefix", param: foreign, roles: []string{"administrator"},
			wantStatus: http.StatusForbidden,
			wantWhy:    "a role merely starting with 'admin' does not grant the override",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("GET", "/", nil)
			c.Set("project_id", caller)
			if tc.roles != nil {
				c.Set("roles", tc.roles)
			}
			if tc.param != "" {
				c.Params = gin.Params{{Key: "id", Value: tc.param}}
			}

			gotID, gotErr := QuotaTargetProject(c, nil)
			switch {
			case tc.wantStatus == 0 && (gotErr != nil || gotID != tc.wantID):
				t.Errorf("QuotaTargetProject() = (%q, %v), want (%q, nil) — %s", gotID, gotErr, tc.wantID, tc.wantWhy)
			case tc.wantStatus != 0 && (gotErr == nil || gotErr.StatusCode != tc.wantStatus):
				t.Errorf("QuotaTargetProject() = (%q, %v), want a %d — %s", gotID, gotErr, tc.wantStatus, tc.wantWhy)
			}
		})
	}
}

// TestQuotaTargetProject_RejectsUnscopedToken: Keystone issues unscoped tokens (no
// project, no roles), and the middleware copies that empty claim into the context. The
// fall-back branch used to return it with ok=true, so "" reached a uuid-typed column and
// the caller got a 500 — "invalid input syntax for type uuid" — instead of a 4xx. No DB
// required: every case here resolves from the request alone.
func TestQuotaTargetProject_RejectsUnscopedToken(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, tc := range []struct {
		name  string
		param string
		roles []string
	}{
		{name: "bare form", param: ""},
		{name: "`default` alias", param: "default"},
		{name: "non-admin naming a project", param: "11111111-1111-1111-1111-111111111111"},
		{name: "admin with the `default` alias", param: "default", roles: []string{"admin"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("GET", "/", nil)
			c.Set("project_id", "") // unscoped
			if tc.roles != nil {
				c.Set("roles", tc.roles)
			}
			if tc.param != "" {
				c.Params = gin.Params{{Key: "id", Value: tc.param}}
			}

			if gotID, gotErr := QuotaTargetProject(c, nil); gotErr == nil || gotErr.StatusCode != http.StatusNotFound {
				t.Errorf("QuotaTargetProject() = (%q, %v); want a 404 for an unscoped token "+
					"(an empty project id reaches a uuid column and 500s)", gotID, gotErr)
			}
		})
	}
}

// TestResolveProjectRefCanonicalisesIDs: an id is stored canonical, and on SQLite it is
// compared as text, so a dash-free or upper-case id — the advertised rgw_compat form, or
// a client's spelling — must still resolve to the project. The admin quota branch relies
// on this (SRC-8).
func TestResolveProjectRefCanonicalisesIDs(t *testing.T) {
	requireDB(t)
	ctx := context.Background()
	var id string
	if err := testPool.QueryRow(ctx,
		`INSERT INTO projects (name, description) VALUES ($1, 'resolve-ref test') RETURNING id::text`,
		"spec028-resolve-"+uuid.NewString()[:8]).Scan(&id); err != nil {
		t.Fatalf("seed project: %v", err)
	}
	t.Cleanup(func() { dbtest.DeleteProject(t, testPool, id) })

	dashFree := strings.ReplaceAll(id, "-", "")
	for _, ref := range []string{id, dashFree, strings.ToUpper(id), strings.ToUpper(dashFree)} {
		got, oerr := ResolveProjectRef(ctx, testPool, ref)
		if oerr != nil || got != id {
			t.Errorf("ResolveProjectRef(%q) = (%q, %v); want (%q, nil)", ref, got, oerr, id)
		}
	}
}

package keystone

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/cobaltcore-dev/lightstack/internal/common"
	"github.com/cobaltcore-dev/lightstack/internal/database/dbtest"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// TestDeleteProjectKeepsResources pins SPEC-035 FR-025 and FR-026: deleting a project removes the
// project, its role assignments and its credentials — what Keystone owns of it — and leaves every
// service's resources with the project's id, as upstream's services keep theirs.
func TestDeleteProjectKeepsResources(t *testing.T) {
	requireDB(t)
	ctx := t.Context()
	r := newIdentityTestRouter()
	project := uuid.NewString()
	t.Cleanup(func() { dbtest.DeleteProject(t, testPool, project) })
	ids := map[string]string{}
	for _, k := range []string{"instances", "server_groups", "networks", "subnets", "ports", "routers", "floating_ips",
		"port_forwardings", "security_groups", "subnet_pools", "address_scopes", "volumes", "snapshots",
		"volume_groups", "images"} {
		ids[k] = uuid.NewString()
	}
	u := uuid.New()
	fip := fmt.Sprintf("198.18.%d.%d", u[0], u[1])
	const admin, member = "00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000004"

	for _, s := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO projects (id, name, description, enabled) VALUES ($1, $2, '', true)`, []any{project, "del-" + project[:8]}},
		{`INSERT INTO instances (id, name, project_id) VALUES ($1, 'kept', $2)`, []any{ids["instances"], project}},
		{`INSERT INTO server_groups (id, name, policies, project_id) VALUES ($1, 'kept', $2, $3)`, []any{ids["server_groups"], []string{"anti-affinity"}, project}},
		{`INSERT INTO networks (id, name, project_id) VALUES ($1, 'kept', $2)`, []any{ids["networks"], project}},
		{`INSERT INTO subnets (id, name, network_id, project_id, cidr) VALUES ($1, 'kept', $2, $3, '10.99.0.0/24')`, []any{ids["subnets"], ids["networks"], project}},
		{`INSERT INTO ports (id, network_id, project_id) VALUES ($1, $2, $3)`, []any{ids["ports"], ids["networks"], project}},
		{`INSERT INTO routers (id, name, project_id) VALUES ($1, 'kept', $2)`, []any{ids["routers"], project}},
		{`INSERT INTO floating_ips (id, project_id, floating_ip_address) VALUES ($1, $2, $3)`, []any{ids["floating_ips"], project, fip}},
		{`INSERT INTO port_forwardings (id, project_id, floatingip_id, internal_port_id, internal_ip_address, external_port, internal_port, protocol)
		  VALUES ($1, $2, $3, $4, '10.99.0.5', 2222, 22, 'tcp')`, []any{ids["port_forwardings"], project, ids["floating_ips"], ids["ports"]}},
		{`INSERT INTO security_groups (id, name, project_id) VALUES ($1, 'kept', $2)`, []any{ids["security_groups"], project}},
		{`INSERT INTO subnet_pools (id, project_id, name, prefixes) VALUES ($1, $2, 'kept', $3)`, []any{ids["subnet_pools"], project, []string{"10.98.0.0/16"}}},
		{`INSERT INTO address_scopes (id, project_id, name, ip_version) VALUES ($1, $2, 'kept', 4)`, []any{ids["address_scopes"], project}},
		{`INSERT INTO volumes (id, project_id, size_gb) VALUES ($1, $2, 1)`, []any{ids["volumes"], project}},
		{`INSERT INTO snapshots (id, volume_id, project_id, size_gb) VALUES ($1, $2, $3, 1)`, []any{ids["snapshots"], ids["volumes"], project}},
		{`INSERT INTO volume_groups (id, project_id, group_type) VALUES ($1, $2, 'default')`, []any{ids["volume_groups"], project}},
		{`INSERT INTO images (id, name, project_id) VALUES ($1, 'kept', $2)`, []any{ids["images"], project}},
		{`INSERT INTO quotas (project_id, resource, hard_limit) VALUES ($1, 'instances', 3)`, []any{project}},
		{`INSERT INTO credentials (user_id, project_id, type, blob) VALUES ($1, $2, 'ec2', '{}')`, []any{admin, project}},
		{`INSERT INTO role_assignments (user_id, project_id, role_id) VALUES ($1, $2, $3)`, []any{admin, project, member}},
	} {
		if _, err := testPool.Exec(ctx, s.sql, s.args...); err != nil {
			t.Fatalf("fixture %q: %v", s.sql, err)
		}
	}

	if code, body := doReq(r, http.MethodDelete, "/v3/projects/"+project, adminHdr); code != http.StatusNoContent {
		t.Fatalf("delete project: code=%d body=%s; want 204", code, body)
	}

	count := func(query string, args ...any) int {
		t.Helper()
		var n int
		if err := testPool.QueryRow(ctx, query, args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return n
	}
	for table, id := range ids {
		if n := count("SELECT count(*) FROM "+table+" WHERE id = $1 AND project_id = $2", id, project); n != 1 {
			t.Errorf("%s %s: %d rows with the deleted project's id; want it kept (FR-026)", table, id, n)
		}
	}
	if n := count("SELECT count(*) FROM quotas WHERE project_id = $1", project); n != 1 {
		t.Errorf("quotas: %d rows of the deleted project; want its quota kept (FR-026)", n)
	}
	if n := count("SELECT count(*) FROM projects WHERE id = $1", project); n != 0 {
		t.Errorf("the project survived its deletion")
	}
	for _, table := range []string{"role_assignments", "credentials"} {
		if n := count("SELECT count(*) FROM "+table+" WHERE project_id = $1", project); n != 0 {
			t.Errorf("%s: %d rows of the deleted project; want none (FR-025)", table, n)
		}
	}
}

// TestTokenOfAGoneProjectIsRefused pins the review's SRC-1: a token scoped to a project validates only
// while its project exists and is enabled, as upstream Keystone's. Without the foreign keys to
// projects, nothing else stops a deleted project's token from creating resources in it.
func TestTokenOfAGoneProjectIsRefused(t *testing.T) {
	requireDB(t)
	ctx := t.Context()
	auth := NewAuthService(testPool, rgwCompatTestSecret, time.Hour)
	project := uuid.NewString()
	t.Cleanup(func() { dbtest.DeleteProject(t, testPool, project) })
	if _, err := testPool.Exec(ctx, `INSERT INTO projects (id, name, description, enabled) VALUES ($1, $2, '', true)`,
		project, "gone-"+project[:8]); err != nil {
		t.Fatalf("project: %v", err)
	}
	token := mintTestToken(t, &TokenClaims{
		UserID: "00000000-0000-0000-0000-000000000001", ProjectID: project,
		RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))},
	})
	validates := func(state string, want bool) {
		t.Helper()
		_, err := auth.ValidateTokenContext(ctx, token)
		if (err == nil) != want {
			t.Errorf("token of a %s project: validation error %v; want valid=%v", state, err, want)
		}
		var apiErr *common.OpenStackError
		if err != nil && (!errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusUnauthorized) {
			t.Errorf("token of a %s project: %v; want 401", state, err)
		}
	}

	validates("live", true)
	if _, err := testPool.Exec(ctx, `UPDATE projects SET enabled = false WHERE id = $1`, project); err != nil {
		t.Fatal(err)
	}
	validates("disabled", false)
	if _, err := testPool.Exec(ctx, `UPDATE projects SET enabled = true WHERE id = $1`, project); err != nil {
		t.Fatal(err)
	}
	if code, body := doReq(newIdentityTestRouter(), http.MethodDelete, "/v3/projects/"+project, adminHdr); code != http.StatusNoContent {
		t.Fatalf("delete project: code=%d body=%s", code, body)
	}
	validates("deleted", false)
}

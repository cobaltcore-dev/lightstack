package neutron

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/cobaltcore-dev/lightstack/internal/database/dbtest"
	"github.com/google/uuid"
)

// TestProjectDeleteKeepsOtherProjectsPorts pins SPEC-035 FR-026 and FR-028: deleting a project that owns
// a shared network leaves the network, and leaves another project's port and floating IP on it, as
// upstream's Neutron, which never learns of the project's deletion, does.
func TestProjectDeleteKeepsOtherProjectsPorts(t *testing.T) {
	requireDB(t)
	ctx := t.Context()
	r := newNeutronTestRouter()
	owner, tenant := uuid.NewString(), uuid.NewString()
	network, subnet, port, fip := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	u := uuid.New()
	for _, p := range []string{owner, tenant} {
		t.Cleanup(func() { dbtest.DeleteProject(t, testPool, p) })
	}
	for _, s := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO projects (id, name, description) VALUES ($1, $2, '')`, []any{owner, "owner-" + owner[:8]}},
		{`INSERT INTO projects (id, name, description) VALUES ($1, $2, '')`, []any{tenant, "tenant-" + tenant[:8]}},
		{`INSERT INTO networks (id, name, project_id, shared) VALUES ($1, 'shared-kept', $2, true)`, []any{network, owner}},
		{`INSERT INTO subnets (id, name, network_id, project_id, cidr) VALUES ($1, 'kept', $2, $3, '10.97.0.0/24')`, []any{subnet, network, owner}},
		{`INSERT INTO ports (id, network_id, project_id) VALUES ($1, $2, $3)`, []any{port, network, tenant}},
		{`INSERT INTO floating_ips (id, project_id, floating_ip_address, port_id) VALUES ($1, $2, $3, $4)`,
			[]any{fip, tenant, fmt.Sprintf("198.19.%d.%d", u[0], u[1]), port}},
	} {
		if _, err := testPool.Exec(ctx, s.sql, s.args...); err != nil {
			t.Fatalf("fixture %q: %v", s.sql, err)
		}
	}

	if _, err := testPool.Exec(ctx, "DELETE FROM projects WHERE id = $1", owner); err != nil {
		t.Fatalf("delete the owning project as Keystone does: %v", err)
	}

	for table, id := range map[string]string{"networks": network, "subnets": subnet, "ports": port, "floating_ips": fip} {
		var n int
		if err := testPool.QueryRow(ctx, "SELECT count(*) FROM "+table+" WHERE id = $1", id).Scan(&n); err != nil || n != 1 {
			t.Errorf("%s %s after the owning project's deletion: %d rows (%v); want it kept", table, id, n, err)
		}
	}
	admin := map[string]string{"X-Test-Project": tenant, "X-Test-Roles": "admin"}
	if code, body := doReq(r, http.MethodGet, "/v2.0/networks/"+network, admin); code != http.StatusOK {
		t.Errorf("admin GET of the deleted project's network: code=%d body=%s; want 200", code, body)
	}
}

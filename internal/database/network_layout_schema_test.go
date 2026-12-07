package database

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// SPEC-033 round 2, T060: the network layout's records and the security groups' names (duplicate
// names, one default per project), as the baseline builds them on both backends. TestSchemaParity
// and TestMigrationsRoundTrip cover their shape and reversibility; these pin what they mean to the
// code that reads them.

const (
	seededProject      = "00000000-0000-0000-0000-000000000002" // seeded by the baseline
	seededDefaultGroup = "00000000-0000-0000-0000-000000000030" // seeded by the baseline
)

// migrationLeg is one backend to migrate: a fresh SQLite file always, and a scratch
// PostgreSQL database when LIGHTSTACK_TEST_DB_URL names one.
type migrationLeg struct {
	name string
	url  string
}

func migrationLegs(t *testing.T, tag string) []migrationLeg {
	t.Helper()
	legs := []migrationLeg{{"sqlite", "sqlite://" + filepath.Join(t.TempDir(), tag+".db")}}
	if env := os.Getenv("LIGHTSTACK_TEST_DB_URL"); strings.HasPrefix(env, "postgres://") || strings.HasPrefix(env, "postgresql://") {
		name := "lightstack_" + tag + "_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
		legs = append(legs, migrationLeg{"postgres", scratchPostgres(t, env, name)})
	}
	return legs
}

// openLeg opens a leg's database through the backend-neutral layer, so the checks below
// are written once in the shared SQL subset.
func openLeg(t *testing.T, url string) DB {
	t.Helper()
	pool := *DefaultPoolConfig()
	pool.MaxConns, pool.MinConns = 2, 1
	db, err := Open(context.Background(), url, Options{Pool: pool})
	if err != nil {
		t.Fatalf("open %s: %v", url, err)
	}
	return db
}

func migrateLegUp(t *testing.T, url string) {
	t.Helper()
	if err := MigrateUp(url, "../../migrations"); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
}

func mustExec(t *testing.T, db DB, sql string, args ...any) {
	t.Helper()
	if _, err := db.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func countLegRows(t *testing.T, db DB, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// insertNetworkAndSubnet creates a network with one /24 subnet in the seeded project.
func insertNetworkAndSubnet(t *testing.T, db DB) (networkID, subnetID string) {
	t.Helper()
	networkID, subnetID = uuid.NewString(), uuid.NewString()
	mustExec(t, db, `INSERT INTO networks (id, name, project_id) VALUES ($1, 'layout-net', $2)`, networkID, seededProject)
	mustExec(t, db, `INSERT INTO subnets (id, name, network_id, project_id, cidr, gateway_ip, ip_version)
		VALUES ($1, 'layout-subnet', $2, $3, '10.84.0.0/24', '10.84.0.1', 4)`, subnetID, networkID, seededProject)
	return networkID, subnetID
}

// insertFloatingIP gives network a floating IP at address, on port's fixed IP, or unassociated for nils.
func insertFloatingIP(db DB, network, address string, port, fixed any) error {
	_, err := db.Exec(context.Background(), `INSERT INTO floating_ips (id, project_id, floating_network_id, floating_ip_address, port_id, fixed_ip_address)
		VALUES ($1, $2, $3, $4, $5, $6)`, uuid.NewString(), seededProject, network, address, port, fixed)
	return err
}

func TestNetworkLayoutSchema(t *testing.T) {
	ctx := context.Background()
	for _, leg := range migrationLegs(t, "layout") {
		t.Run(leg.name, func(t *testing.T) {
			migrateLegUp(t, leg.url)
			db := openLeg(t, leg.url)
			defer db.Close()

			t.Run("allocation pools follow their subnet", func(t *testing.T) {
				_, subnetID := insertNetworkAndSubnet(t, db)
				mustExec(t, db, `INSERT INTO subnet_allocation_pools (subnet_id, first_ip, last_ip)
					VALUES ($1, '10.84.0.10', '10.84.0.20'), ($1, '10.84.0.30', '10.84.0.40')`, subnetID)
				var first, last string
				if err := db.QueryRow(ctx, `SELECT id, first_ip, last_ip FROM subnet_allocation_pools
					WHERE subnet_id = $1 ORDER BY first_ip LIMIT 1`, subnetID).Scan(new(string), &first, &last); err != nil {
					t.Fatalf("read a pool back: %v", err)
				}
				if first != "10.84.0.10" || last != "10.84.0.20" {
					t.Errorf("pool read back as %s-%s; want 10.84.0.10-10.84.0.20", first, last)
				}
				var stored *bool
				if err := db.QueryRow(ctx, `SELECT pools_stored FROM subnets WHERE id = $1`, subnetID).Scan(&stored); err != nil {
					t.Fatalf("subnets.pools_stored: %v", err)
				}
				if stored != nil {
					t.Errorf("pools_stored of a subnet that never set it = %v; want NULL (the default pool, FR-032a)", *stored)
				}
				mustExec(t, db, `UPDATE subnets SET pools_stored = $1 WHERE id = $2`, true, subnetID)
				mustExec(t, db, `DELETE FROM subnets WHERE id = $1`, subnetID)
				if n := countLegRows(t, db, `SELECT count(*) FROM subnet_allocation_pools WHERE subnet_id = $1`, subnetID); n != 0 {
					t.Errorf("%d pools left after their subnet was deleted; want them deleted with it", n)
				}
			})

			t.Run("a port records its binding", func(t *testing.T) {
				networkID, _ := insertNetworkAndSubnet(t, db)
				portID := uuid.NewString()
				mustExec(t, db, `INSERT INTO ports (id, network_id, project_id) VALUES ($1, $2, $3)`, portID, networkID, seededProject)
				var host *string
				if err := db.QueryRow(ctx, `SELECT binding_host_id FROM ports WHERE id = $1`, portID).Scan(&host); err != nil {
					t.Fatalf("ports.binding_host_id: %v", err)
				}
				if host != nil {
					t.Errorf("binding_host_id of a new port = %q; want NULL", *host)
				}
				mustExec(t, db, `UPDATE ports SET binding_host_id = $1 WHERE id = $2`, "node-a", portID)
				if err := db.QueryRow(ctx, `SELECT binding_host_id FROM ports WHERE id = $1`, portID).Scan(&host); err != nil || host == nil || *host != "node-a" {
					t.Errorf("binding_host_id read back as %v, %v; want node-a", host, err)
				}
			})

			t.Run("a router gateway port has no project", func(t *testing.T) {
				// As upstream's (FR-038).
				networkID, _ := insertNetworkAndSubnet(t, db)
				mustExec(t, db, `INSERT INTO ports (id, network_id, project_id, device_owner) VALUES ($1, $2, NULL, 'network:router_gateway')`,
					uuid.NewString(), networkID)
			})

			t.Run("a connection-tracking zone belongs to one network", func(t *testing.T) {
				a, _ := insertNetworkAndSubnet(t, db)
				b, _ := insertNetworkAndSubnet(t, db)
				c, _ := insertNetworkAndSubnet(t, db)
				// Networks without a zone may be many.
				if n := countLegRows(t, db, `SELECT count(*) FROM networks WHERE id IN ($1, $2, $3) AND ct_zone IS NULL`, a, b, c); n != 3 {
					t.Fatalf("%d of 3 new networks have no zone; want all three", n)
				}
				mustExec(t, db, `UPDATE networks SET ct_zone = 4097 WHERE id = $1`, a)
				mustExec(t, db, `UPDATE networks SET ct_zone = 4098 WHERE id = $1`, b)
				_, err := db.Exec(ctx, `UPDATE networks SET ct_zone = 4097 WHERE id = $1`, c)
				if !IsUniqueViolation(err) {
					t.Errorf("a second network taking zone 4097 = %v; want a unique violation", err)
				}
			})

			t.Run("a group carries a revision and is stateful unless told otherwise", func(t *testing.T) {
				id := uuid.NewString()
				mustExec(t, db, `INSERT INTO security_groups (id, name, project_id) VALUES ($1, 'layout-web', $2)`, id, seededProject)
				var revision int
				var stateful bool
				if err := db.QueryRow(ctx, `SELECT revision_number, stateful FROM security_groups WHERE id = $1`, id).Scan(&revision, &stateful); err != nil {
					t.Fatalf("read revision_number and stateful: %v", err)
				}
				if revision != 0 || !stateful {
					t.Errorf("a new group has revision %d, stateful %v; want 0, true (FR-050, FR-051)", revision, stateful)
				}
				mustExec(t, db, `UPDATE security_groups SET stateful = $1, revision_number = revision_number + 1 WHERE id = $2`, false, id)
				if err := db.QueryRow(ctx, `SELECT revision_number, stateful FROM security_groups WHERE id = $1`, id).Scan(&revision, &stateful); err != nil {
					t.Fatal(err)
				}
				if revision != 1 || stateful {
					t.Errorf("after the update: revision %d, stateful %v; want 1, false", revision, stateful)
				}
			})

			t.Run("the seeded default admits its own members", func(t *testing.T) {
				rows, err := db.Query(ctx, `SELECT ethertype, COALESCE(remote_ip_prefix, '') FROM security_group_rules
					WHERE security_group_id = $1 AND direction = 'ingress' AND remote_group_id = $1
					ORDER BY ethertype`, seededDefaultGroup)
				if err != nil {
					t.Fatal(err)
				}
				var got []string
				for rows.Next() {
					var ethertype, prefix string
					if err := rows.Scan(&ethertype, &prefix); err != nil {
						t.Fatal(err)
					}
					if prefix != "" {
						t.Errorf("the %s member rule carries remote_ip_prefix %q; want none (cloud-storage#528)", ethertype, prefix)
					}
					got = append(got, ethertype)
				}
				rows.Close()
				if strings.Join(got, ",") != "IPv4,IPv6" {
					t.Errorf("default's ingress rules with itself as remote group: %v; want IPv4 and IPv6 (FR-043)", got)
				}
				// Still no ingress rule open to every address.
				if n := countLegRows(t, db, `SELECT count(*) FROM security_group_rules WHERE security_group_id = $1
					AND direction = 'ingress' AND remote_group_id IS NULL AND remote_ip_prefix IS NULL`, seededDefaultGroup); n != 0 {
					t.Errorf("default has %d ingress rules open to every address; want none", n)
				}
			})

			t.Run("a fixed IP has one floating IP of a network", func(t *testing.T) {
				// As upstream's uniq_floatingips0floatingnetworkid0fixedportid0fixedipaddress (FR-029, SPEC-033 T313).
				fipNetwork, _ := insertNetworkAndSubnet(t, db)
				other, _ := insertNetworkAndSubnet(t, db)
				fipPort := uuid.NewString()
				mustExec(t, db, `INSERT INTO ports (id, network_id, project_id) VALUES ($1, $2, $3)`, fipPort, fipNetwork, seededProject)
				if err := insertFloatingIP(db, fipNetwork, "203.0.113.1", fipPort, "10.84.0.5"); err != nil {
					t.Fatalf("the first floating IP on the fixed IP: %v", err)
				}
				if err := insertFloatingIP(db, fipNetwork, "203.0.113.2", fipPort, "10.84.0.5"); !IsUniqueViolation(err) {
					t.Errorf("a second floating IP of the network on the fixed IP = %v; want a unique violation", err)
				}
				if err := insertFloatingIP(db, other, "203.0.113.3", fipPort, "10.84.0.5"); err != nil {
					t.Errorf("a floating IP of another network on the fixed IP: %v; want it allowed", err)
				}
				// Overlapping internal networks: the same address on another port is another fixed IP.
				twin := uuid.NewString()
				mustExec(t, db, `INSERT INTO ports (id, network_id, project_id) VALUES ($1, $2, $3)`, twin, other, seededProject)
				if err := insertFloatingIP(db, fipNetwork, "203.0.113.7", twin, "10.84.0.5"); err != nil {
					t.Errorf("a floating IP of the network on another port's same address: %v; want it allowed", err)
				}
				for _, address := range []string{"203.0.113.4", "203.0.113.5"} {
					if err := insertFloatingIP(db, fipNetwork, address, nil, nil); err != nil {
						t.Errorf("an unassociated floating IP beside another: %v; want unassociated ones never to collide", err)
					}
				}
			})
		})
	}
}

func TestSecurityGroupNamesSchema(t *testing.T) {
	ctx := context.Background()
	for _, leg := range migrationLegs(t, "sgnames") {
		t.Run(leg.name, func(t *testing.T) {
			migrateLegUp(t, leg.url)
			db := openLeg(t, leg.url)
			defer db.Close()

			t.Run("names may repeat", func(t *testing.T) {
				mustExec(t, db, `INSERT INTO security_groups (id, name, project_id) VALUES ($1, 'sg-dup', $3), ($2, 'sg-dup', $3)`,
					uuid.NewString(), uuid.NewString(), seededProject)
				if n := countLegRows(t, db, `SELECT count(*) FROM security_groups WHERE project_id = $1 AND name = 'sg-dup'`, seededProject); n != 2 {
					t.Errorf("%d groups named sg-dup; want 2 (FR-026)", n)
				}
			})

			t.Run("one default per project", func(t *testing.T) {
				_, err := db.Exec(ctx, `INSERT INTO security_groups (id, name, project_id) VALUES ($1, 'default', $2)`, uuid.NewString(), seededProject)
				if !IsUniqueViolation(err) {
					t.Errorf("a second default in the seeded project = %v; want a unique violation", err)
				}
				// Another project's default is its own.
				other := uuid.NewString()
				mustExec(t, db, `INSERT INTO projects (id, name) VALUES ($1, $2)`, other, "sg-"+other[:8])
				mustExec(t, db, `INSERT INTO security_groups (id, name, project_id) VALUES ($1, 'default', $2)`, uuid.NewString(), other)
			})
		})
	}
}

// SPEC-033 T227: without UNIQUE (project_id, name), security_groups needs an index of its own led by
// project_id, which the lookups of a project's group by name and the per-project listings use; the
// baseline creates one on both backends.
func TestSecurityGroupsKeepAProjectIndex(t *testing.T) {
	for _, leg := range migrationLegs(t, "sgidx") {
		t.Run(leg.name, func(t *testing.T) {
			migrateLegUp(t, leg.url)
			db := openLeg(t, leg.url)
			defer db.Close()
			query := `SELECT count(*) FROM sqlite_schema WHERE type = 'index' AND tbl_name = 'security_groups' AND sql LIKE '%(project_id, name)'`
			if leg.name == "postgres" {
				query = `SELECT count(*) FROM pg_indexes WHERE tablename = 'security_groups' AND indexdef LIKE '%(project_id, name)'`
			}
			if n := countLegRows(t, db, query); n != 1 {
				t.Errorf("%d index(es) on security_groups (project_id, name); want one", n)
			}
		})
	}
}

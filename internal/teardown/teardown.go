// Package teardown implements Lightstack's release-scoped cleanup: the purge the Helm
// pre-delete hook runs on `dataRetentionPolicy: delete` (SPEC-010 / issue #53,
// cloud-storage#472).
//
// It removes everything Lightstack generated on the node and leaves the database to its
// operator (the DB is read to enumerate what to purge, but never reset). Order:
//   - compute: destroy + undefine the release's libvirt domains
//   - network: remove all host network state (the port firewall, the routers' and the
//     networks' DHCP namespaces with their dnsmasq, proxy entries and host routes,
//     bridges, and what earlier layouts left) — delegated to neutron.PurgeRealModeNetworkState
//   - storage: remove every node-local tree under /var/lib/lightstack (images, volumes,
//     instances [VM disks], cloud-init ISOs, dhcp)
//
// Best-effort and idempotent per artifact (a missing artifact is success, FR-008)
// but fail-closed overall: it returns an error if any required class could not be
// purged, so the blocking hook fails and uninstall halts (FR-001/016). An
// unreachable database is ignored, not fatal (C9): host state is then purged
// best-effort (storage trees + what the network fallback recognises by name). It runs in the existing single
// binary as `lightstack cleanup` (FR-010), is Kubernetes-API-free (research R1), and is
// stub-safe (Constitution IV). Networked backends (RBD/S3) and the global
// net.ipv4.ip_forward sysctl are deliberately left alone (operator-owned / host-wide).
package teardown

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/cobaltcore-dev/lightstack/internal/common"
	"github.com/cobaltcore-dev/lightstack/internal/database"
	"github.com/cobaltcore-dev/lightstack/internal/neutron"
	"github.com/cobaltcore-dev/lightstack/pkg/hypervisor"
	"github.com/cobaltcore-dev/lightstack/pkg/networking"
	"github.com/cobaltcore-dev/lightstack/pkg/paths"
	"github.com/rs/zerolog/log"
)

// Options controls a teardown run.
type Options struct {
	DryRun bool // enumerate and log only; delete nothing
}

// Inventory is the release-scoped compute set. Network purge self-enumerates (via
// the neutron service); storage purge is wholesale by directory.
type Inventory struct {
	DomainIDs []string // libvirt domain UUIDs (instances.libvirt_domain_id)
	enumErr   error    // domain-enumeration error (DB reachable but the query failed) → fail the compute class
}

// deps are the side-effecting operations execute() drives. They are function fields,
// not concrete managers, for two reasons: purgeNetwork has two real implementations
// (neutron.PurgeRealModeNetworkState when the DB is reachable; the by-name
// fallback when it is not, C9), and tests replace all three with fakes so execute()
// runs without libvirt/netlink/DB (the deliberate test seam, Constitution IV).
type deps struct {
	deleteDomain func(ctx context.Context, id string) error
	purgeNetwork func() error // remove all host network state (DB-driven, or the by-name fallback)
	purgeStorage func() error // RemoveAll the node-local /var/lib/lightstack trees (never RBD/S3 — C4/FR-015)
	// purgeDatabase RemoveAll's the node-local SQLite db/ directory. execute() calls it ONLY
	// after every other class purged cleanly, so a failed teardown leaves the database — the
	// inventory a retry reads to enumerate domains and network state — in place (SPEC-029
	// FR-013). Absent on PostgreSQL and real-mode-only nodes (RemoveAll of a missing dir is nil).
	purgeDatabase func() error
	// closeDB closes the enumeration connection. It runs AFTER the network purge (which
	// queries the DB) and BEFORE the SQLite db/ directory is removed, so that directory is
	// never unlinked while a connection holds -wal/-shm (SPEC-029 FR-013). nil when the DB
	// was unreachable or on the no-DB path.
	closeDB func()
}

// Run wires the real managers from cfg, enumerates the release's state, and purges
// it. This is the entrypoint the `lightstack cleanup` subcommand invokes.
func Run(ctx context.Context, cfg *common.Config, opts Options) error {
	// Host hypervisor. Stub mode → no-op; real mode → connects to host libvirtd.
	vmMgr, err := hypervisor.NewVMManager(cfg.Nova.LibvirtURI, cmp.Or(cfg.Nova.LibvirtMode, "stub"))
	if err != nil {
		return fmt.Errorf("teardown: connect hypervisor: %w", err)
	}
	defer vmMgr.Close()

	netMode := cmp.Or(cfg.Neutron.NetworkingMode, "stub")
	d := deps{
		deleteDomain:  vmMgr.DeleteVM,
		purgeStorage:  purgeLocalStorage,
		purgeDatabase: func() error { return purgeLocalDatabase(cfg.Database.URL) },
	}

	// The DB is operator-owned: read it to enumerate, never reset it. If it is
	// unreachable, ignore it (C9) and fall back to host-only cleanup. MustExist: a
	// missing SQLite file is unreachable too — cleanup never creates one, and the
	// error names the path.
	var inv Inventory
	dbReachable := false
	if pool, connErr := database.Open(ctx, cfg.Database.URL, database.Options{MustExist: true}); connErr != nil {
		log.Warn().Err(connErr).Msg("teardown: database unreachable — ignoring it (operator-owned); host cleanup is best-effort (C9)")
		fallback := nodePrefixPurge(netMode)
		d.purgeNetwork = func() error { return fallback.run(ctx) }
		// DomainIDs stay empty: without the DB we can't enumerate domains, so compute
		// (libvirt domains) is NOT purged on this path — they are left for the operator
		// (C9, accepted limitation). Storage trees + the by-name network fallback still run.
	} else {
		dbReachable = true
		// execute() closes this before the storage purge so the SQLite db/ directory can be
		// removed last without a live connection holding -wal/-shm (SPEC-029 FR-013). The
		// once-guard plus the deferred call make it safe if execute returns early.
		var closeOnce sync.Once
		d.closeDB = func() { closeOnce.Do(pool.Close) }
		defer d.closeDB()
		inv.DomainIDs, inv.enumErr = enumerateDomainIDs(ctx, pool)
		neutronSvc := neutron.NewService(pool, cfg.Release, netMode, nil)
		d.purgeNetwork = func() error { return neutronSvc.PurgeRealModeNetworkState(ctx) }
	}

	return execute(ctx, d, inv, opts, dbReachable)
}

// execute purges compute → network → storage. Best-effort + idempotent per
// artifact; fail-closed overall (research R3/R9). No database reset (operator-owned).
// dbReachable reflects whether the DB could be enumerated: on the false (C9) path
// only storage + prefixed namespaces are purged, so the closing message is qualified.
func execute(ctx context.Context, d deps, inv Inventory, opts Options, dbReachable bool) error {
	compute := runDeletes("compute", inv.DomainIDs, opts.DryRun, func(id string) error { return d.deleteDomain(ctx, id) })
	if inv.enumErr != nil {
		// DB was reachable but the domain-enumeration query failed: compute could not
		// be completed, so fail the class (fail-closed) rather than report success.
		compute.failed++
		log.Error().Err(inv.enumErr).Msg("teardown: compute enumeration failed")
	}

	network := classResult{name: "network"}
	if opts.DryRun {
		log.Info().Msg("teardown: would purge host network state (dry-run)")
	} else if err := d.purgeNetwork(); err != nil {
		network.failed++
		log.Error().Err(err).Msg("teardown: network purge failed")
	} else {
		network.purged++
	}

	// Close the enumeration connection before the SQLite db/ directory is removed: the network
	// purge above queried it, and db/ is removed below once every class is clean, which must
	// not happen while a connection holds -wal/-shm (SPEC-029 FR-013). nil on the
	// unreachable / no-DB path.
	if d.closeDB != nil && !opts.DryRun {
		d.closeDB()
	}

	stor := classResult{name: "storage"}
	if opts.DryRun {
		log.Info().Msg("teardown: would purge node-local storage trees (dry-run)")
	} else if err := d.purgeStorage(); err != nil {
		stor.failed++
		log.Error().Err(err).Msg("teardown: node-local storage purge failed")
	} else {
		stor.purged++
	}

	var failed []string
	for _, r := range []classResult{compute, network, stor} {
		log.Info().Str("class", r.name).Int("purged", r.purged).Int("absent", r.absent).Int("failed", r.failed).Msg("teardown: class summary")
		if r.failed > 0 {
			failed = append(failed, r.name)
		}
	}
	if len(failed) > 0 {
		// A class failed, so the uninstall will be retried. Leave the node-local SQLite
		// database — the inventory the retry reads to enumerate the release's domains and
		// network state — in place rather than removing it here: a deleted file makes the
		// retry's MustExist open fail, fall back to the DB-unreachable path (which cannot
		// enumerate domains), and report best-effort success with host state still present
		// (SPEC-029 FR-013).
		return fmt.Errorf("teardown incomplete: failed to purge %s", strings.Join(failed, ", "))
	}
	// Every class purged cleanly, so the inventory is no longer needed: remove the node-local
	// SQLite db/ directory last (delete policy). closeDB already ran above, so no connection
	// holds -wal/-shm (SPEC-029 FR-013); the dir is absent on PostgreSQL and real-mode-only
	// nodes (RemoveAll of a missing dir is nil). Skipped on dry-run.
	if !opts.DryRun {
		if err := d.purgeDatabase(); err != nil {
			log.Error().Err(err).Msg("teardown: node-local database purge failed")
			return fmt.Errorf("teardown incomplete: failed to purge database")
		}
	}
	if dbReachable {
		log.Info().Msg("teardown: complete — no lightstack-generated host state remaining (database left to its operator)")
	} else {
		log.Warn().Msg("teardown: complete (best-effort) — DB unreachable, so storage + prefixed namespaces were purged; host bridges/iptables/domains could not be enumerated and may remain (C9)")
	}
	return nil
}

// classResult tallies one purge class for the fail-closed roll-up + audit log.
type classResult struct {
	name                   string
	purged, absent, failed int
}

// runDeletes applies del to each id. A not-found / already-absent result is success
// (idempotency, FR-008); any other error is a class failure.
func runDeletes(name string, ids []string, dryRun bool, del func(id string) error) classResult {
	r := classResult{name: name}
	for _, id := range ids {
		if id == "" {
			continue
		}
		if dryRun {
			log.Info().Str("id", id).Msg("teardown: would purge (dry-run)")
			r.purged++
			continue
		}
		switch err := del(id); {
		case err == nil:
			r.purged++
		case isAbsent(err):
			r.absent++
		default:
			r.failed++
			log.Error().Err(err).Str("id", id).Msg("teardown: purge failed")
		}
	}
	return r
}

// isAbsent reports whether err indicates the artifact was already gone, which
// teardown treats as success (idempotency, FR-008).
func isAbsent(err error) bool {
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "not found") ||
		strings.Contains(s, "no such") ||
		strings.Contains(s, "does not exist") ||
		strings.Contains(s, "already")
}

// purgeLocalStorage removes every node-local storage tree under /var/lib/lightstack — VM
// disk overlays (instances/), config-drive ISOs (cloud-init/), local Glance images
// (images/), local Cinder volumes (volumes/), dnsmasq state (dhcp/), and the console's
// token projection and guest sockets (console-tokens/, console-sockets/; SPEC-021
// FR-017b — the proxy goes in the same uninstall, and the next start recreates both
// with the right owner). It removes
// ONLY local hostPath data — never networked RBD/S3 backends (operator-owned,
// C4/FR-015). Covers DB-tracked and orphaned files (FR-006) and needs no database
// (C9); the trees are single-release per node (FR-003b). Removing an absent dir is nil.
func purgeLocalStorage() error {
	for _, dir := range paths.StorageTrees() {
		if err := os.RemoveAll(dir); err != nil {
			return fmt.Errorf("remove %s: %w", dir, err)
		}
	}
	return nil
}

// purgeLocalDatabase removes the node-local SQLite database for dbURL. It removes the directory
// holding the file the binary opened at the URL's path (lightstack.db, -wal and -shm) — not a
// fixed db/, so a non-default database.url is purged too rather than left behind for a reinstall
// to reopen against deleted backing storage (SPEC-029 FR-013/FR-004). execute() calls it ONLY
// after every other class purged cleanly and after closeDB, so a failed teardown preserves the
// inventory for the retry and no connection holds -wal/-shm. It never RemoveAll's the state root
// itself (the mount, which holds the other trees); a database placed directly in the root has
// only its own files removed. Returns nil for PostgreSQL (no node-local database); RemoveAll of
// a missing path is nil.
func purgeLocalDatabase(dbURL string) error {
	path, ok := database.SQLiteFilePath(dbURL)
	if !ok {
		return nil
	}
	// Remove the database file and its WAL sidecars, and only those: a database URL owns that
	// file, not everything beside it. A custom or shared directory — or a path outside the state
	// root, which the bare binary accepts — may hold unrelated files or other databases, so the
	// directory is never removed recursively. An already-absent file is success.
	for _, f := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove %s: %w", f, err)
		}
	}
	// The one directory Lightstack owns is the canonical paths.DBDir(); remove it when the files
	// above leave it empty, so a delete-policy teardown leaves nothing behind there. os.Remove is
	// non-recursive, so a db/ that still holds another file is kept; any other directory is never
	// removed.
	if dir := filepath.Dir(path); filepath.Clean(dir) == filepath.Clean(paths.DBDir()) {
		if entries, err := os.ReadDir(dir); err == nil && len(entries) == 0 {
			if err := os.Remove(dir); err != nil {
				return fmt.Errorf("remove %s: %w", dir, err)
			}
		}
	}
	return nil
}

// enumerateDomainIDs returns the libvirt domain UUIDs the release created. A query
// or iteration error is returned (not swallowed) so the caller fails the compute
// class: the DB is reachable here, so a failed enumeration means compute could not
// be completed (fail-closed, FR-001/016).
func enumerateDomainIDs(ctx context.Context, pool database.DB) ([]string, error) {
	rows, err := pool.Query(ctx,
		`SELECT libvirt_domain_id FROM instances WHERE libvirt_domain_id IS NOT NULL AND libvirt_domain_id <> ''`)
	if err != nil {
		return nil, fmt.Errorf("enumerate domains: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var s string
		if e := rows.Scan(&s); e != nil {
			return nil, fmt.Errorf("scan domain id: %w", e)
		}
		if s != "" {
			ids = append(ids, s)
		}
	}
	return ids, rows.Err()
}

// prefixPurge is the DB-unreachable network fallback (C9, SPEC-033 research R48): it removes what it
// recognises by name alone, and nothing else — the namespaces the managers hold, named light-ns-,
// qrouter- or qdhcp- and a lower-case UUID, as the reconciler recognises them (SPEC-033 T222).
// An older deployment's project namespace is deleted; a router's or a network's DHCP namespace is
// converged to absent with what hangs off it on the host — the router's proxy entries and routes, the
// DHCP's dnsmasq; then the node's whole port firewall goes. Host bridges cannot be told from others
// without the database and are left for the operator (logged).
type prefixPurge struct {
	uplink  string
	routers interface {
		HeldRouters(ctx context.Context) ([]string, error)
		ConvergeRouter(ctx context.Context, routerID string, state *networking.RouterState, uplink string) error
	}
	dhcp interface {
		HeldNetworks(ctx context.Context) ([]string, error)
		ConvergeDHCP(ctx context.Context, networkID string, state *networking.DHCPState) error
	}
	projects interface {
		HeldProjects(ctx context.Context) ([]string, error)
		DeleteNamespace(ctx context.Context, projectID string) error
	}
	firewall interface {
		RemoveAll(ctx context.Context) error
	}
}

// nodePrefixPurge wires the fallback to the node.
func nodePrefixPurge(netMode string) prefixPurge {
	uplink, err := networking.DefaultUplinkInterface()
	if err != nil {
		log.Warn().Err(err).Msg("teardown: no uplink detected — the routers' proxy entries stay (fallback)")
	}
	return prefixPurge{
		uplink:   uplink,
		routers:  networking.NewRouterManager(netMode),
		dhcp:     networking.NewDHCPManager(netMode),
		projects: networking.NewNetworkNamespaceManager(netMode),
		firewall: networking.NewFirewallManager(netMode),
	}
}

// run removes every namespace it recognises, then the port firewall. Each removal is independent: a
// failure fails the purge (fail-closed) and the rest still go.
func (p prefixPurge) run(ctx context.Context) error {
	failures := 0
	fail := func(err error, what, name string) {
		if err != nil {
			failures++
			log.Warn().Err(err).Str("name", name).Msg("teardown: " + what + " (fallback)")
		}
	}
	// A listing that fails cannot be removed from; it fails the network class (fail-closed) rather
	// than report a clean purge, and the rest still goes.
	projects, err := p.projects.HeldProjects(ctx)
	fail(err, "list the project namespaces", "")
	for _, id := range projects {
		fail(p.projects.DeleteNamespace(ctx, id), "delete a project namespace", id)
	}
	routers, err := p.routers.HeldRouters(ctx)
	fail(err, "list the routers' namespaces", "")
	for _, id := range routers {
		fail(p.routers.ConvergeRouter(ctx, id, nil, p.uplink), "remove a router", id)
	}
	networks, err := p.dhcp.HeldNetworks(ctx)
	fail(err, "list the networks' DHCP namespaces", "")
	for _, id := range networks {
		fail(p.dhcp.ConvergeDHCP(ctx, id, nil), "remove a network's DHCP", id)
	}
	fail(p.firewall.RemoveAll(ctx), "remove the port firewall", "")
	log.Warn().Msg("teardown: DB-unreachable fallback purged by name; host bridges are not enumerable without the DB")
	if failures > 0 {
		return fmt.Errorf("network fallback: %d removal(s) failed", failures)
	}
	return nil
}

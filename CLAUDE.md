# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

Lightstack is a lightweight OpenStack implementation in Go, inspired by K3s. It provides a single small static binary that implements the five core OpenStack services (Keystone, Nova, Neutron, Cinder, Glance), a Placement stub, and an EC2-compatible metadata service. Terraform compatibility is **validated for one topology**, not literally 100% — see the qualifiers below.

**Core Philosophy:**
- **Terraform Compatibility First**: The unmodified Terraform OpenStack provider is validated for compute, networks, security groups, and volumes on the sc007 topology; see `docs/compatibility/TERRAFORM_COMPATIBILITY_REPORT.md` and `docs/blueprint.md` §6 for the scope, the port-id workaround, and the object-storage exclusion
- **UI/CLI Compatibility**: OpenStack CLI works identically; Horizon's dashboard is **usable for resource management**, with its open UI gaps listed in `docs/compatibility/HORIZON_COMPATIBILITY_REPORT.md`
- **Drop-in Replacement**: Migrating from OpenStack is designed to be low-friction, but the Terraform path is not literally zero-modification — it needs a one-line port-id workaround, is validated on one real-mode (non-CI) topology, and does not serve Terraform's Swift-based object storage; see `docs/blueprint.md` §6 and the [Terraform compatibility report](docs/compatibility/TERRAFORM_COMPATIBILITY_REPORT.md)
- **Synchronous Operations**: No message queues - operations complete before API returns
- **Fail-Fast Design**: Bound external calls and surface dependency failures; native RBD uses a 1-second connection limit and 10-second monitor/OSD limits
- **Multi-mode Support**: Each service supports stub mode (development) and real mode (production)

## Project Principles

The governing document is **`.specify/memory/constitution.md`** — the Lightstack-specific constitution
(v1.6.0). Every feature spec and plan is gated against it, and product code cites it by article
(`internal/nova/microversion.go`, `internal/nova/server_filter.go`). It has six principles:

1. **I. OpenStack Flamingo API Compatibility** (NON-NEGOTIABLE) — Flamingo is the reference; upstream
   behaviour is never invented. Deliberate divergences are permitted only under the four limits stated
   in the article and must be registered in its **Known Divergences from Upstream** table.
2. **II. Synchronous Operations** — no message queues, no async state machines; the stated exceptions
   (reconciliation loops, a change undone when its external work fails, a removal applied before its
   record goes) carry their own limits.
3. **III. Fail-Fast Design** — external dependency failures return immediately; nothing is retried
   behind the request.
4. **IV. Multi-Mode Architecture** — stub and real mode per service; real mode **never** falls back to
   stub. An unreachable dependency is an outage, not a reason to return fake data.
5. **V. Project Isolation** — every resource is scoped by `project_id`; the network-isolation bullet
   names the bridges, router and DHCP namespaces and per-port chains that actually exist.
6. **VI. Single Binary Deployment** — one binary, one process, several listeners.

**SPEC-000 is priority zero**: OpenStack API compliance. Upstream OpenStack behavior is the reference implementation — never invent semantics. Every specification must comply with SPEC-000 (see `docs/specs/SPEC-000-COMPLIANCE-ADDENDUM.md`).

The nine "Library-First … Integration-First" articles in `.claude/memory/constitution.md` are the
generic spec-kit defaults this repository ships but does **not** gate against. Do not cite them as
governing; when they disagree with `.specify/memory/constitution.md`, that file wins.

## Development Workflow

Significant changes follow the spec pattern (see `docs/specs/README.md`):

```
specify → plan → tasks → implement → validate
```

- Each feature lives in `docs/specs/NNN-name/` containing `spec.md`, `plan.md`, `tasks.md`, and usually `contracts/` and `checklists/` subdirectories. Read the relevant spec before changing a feature it covers.
- **API-surface changes need contract tests** in `test/contract/` (gophercloud-based). If you add or change an endpoint's behavior, add or extend a contract test there.
- **Every commit needs a DCO sign-off**: `Signed-off-by: Name <name@sap.com>` (use `git commit -s`). The "SAP Sign-off Check" CI job rejects PR commits missing a valid `@sap.com` trailer.
- **Comprehensive review-fix loops are the norm**. Reviews are documented under `docs/review/`; findings are worked until the report is CLEAN. Expect to iterate.
- Commit messages follow the conventional commits format (see below).

## Build and Development Commands

### Quick Start with Docker Compose

```bash
# Start all services (PostgreSQL + lightstack)
docker compose -f deployments/docker-compose.yml up -d

# Configure environment (OS_AUTH_URL, OS_USERNAME, etc.)
source ~/.lightstack-env

# Test it works
openstack token issue
```

### Building and Running

```bash
# Build the main binary
make build                    # Outputs bin/lightstack and bin/lightstack-migrate

# Run with configuration
make run                      # Builds and starts with config/lightstack.yaml

# Development with hot reload (requires air)
make dev                      # Auto-restarts on code changes

# Clean build artifacts
make clean
```

### Testing

```bash
# Unit tests (excludes test/contract — use 'make test-contract' for those)
make test

# Test a specific package
go test ./internal/nova/...

# DB-backed unit tests: set LIGHTSTACK_TEST_DB_URL to an existing scratch
# database the test may MIGRATE (the harness connects and migrates; it does
# not create the database — see internal/common/maindb_test.go; e.g. from
# 'make db-up', then create lightstack_test once). When unset, DB-backed
# tests skip instead of failing.
LIGHTSTACK_TEST_DB_URL=postgres://lightstack:secret@localhost:5432/lightstack_test make test

# Contract tests (gophercloud; requires a running Lightstack — the target
# refuses to start otherwise)
make test-contract

# Integration tests (bash suites driving the OpenStack CLI; requires a
# running Lightstack)
make test-integration

# Helm chart tests (lint + template + unittest; no cluster, no running
# Lightstack; requires helm + the helm-unittest plugin — 'make install-tools')
make chart-test
```

### Database Operations

```bash
# Start PostgreSQL (Docker) — the compose stacks run postgres:18.7-alpine
make db-up                    # Starts a postgres container (POSTGRES_VERSION, default 18)

# Run migrations (DB_URL selects the backend: postgres://… or sqlite:///abs/path)
make migrate                  # lightstack-migrate up; golang-migrate's migrate CLI cannot read the folder

# Stop PostgreSQL
make db-down                  # Stops and removes container

# Schema changes (SPEC-032): fragments in migrations/next/, frozen per release
make migration-fragment TICKET=596 NAME=add-volume-note   # empty up/down fragment pair
make migrations-freeze RELEASE=v0.8.0                     # on main, when cutting a release
```

### Code Quality

```bash
# Format code
make fmt                      # Runs go fmt

# Lint code
make lint                     # Runs pinned golangci-lint (built from the tools/ module)

# Install development tools
make install-tools            # Installs air, golangci-lint, helm and the helm-unittest plugin
```

## Architecture Overview

### Service Structure

Lightstack runs as a single process (`cmd/lightstack/main.go`) that starts seven HTTP listeners on different ports:
- **Keystone** (35357): Identity service, JWT-based authentication
- **Nova** (8774): Compute service, VM lifecycle via libvirt
- **Neutron** (9696): Network service, bridges and VXLAN via netlink, routers/DHCP in namespaces
- **Cinder** (8776): Block storage, multi-backend support (local/RBD)
- **Glance** (9292): Image service, multi-backend with hybrid failover
- **Placement** (8778): Stub of the placement service
- **Metadata** (8775): EC2-compatible metadata service (no auth)

Each service is initialized in `main.go` with its configuration and shares:
- **Database**: one `database.DB` — a PostgreSQL pool, or one SQLite file on a single node
- **Auth middleware**: Shared JWT token validation via `keystone.AuthService`
- **Logging middleware**: Structured JSON logging

The binary also dispatches subcommands: `lightstack cleanup` (SPEC-010 teardown), `lightstack healthcheck` (node health probes), and `lightstack console-tokens list|purge` (SPEC-021 noVNC token inspection). A separate `cmd/lightstack-migrate` binary applies migrations.

### Code Organization

```
cmd/lightstack/              # Main binary (server + cleanup/console-tokens/healthcheck subcommands)
cmd/lightstack-migrate/      # Standalone migration binary
internal/                    # Private packages
├── keystone/               # Identity - JWT auth, service catalog
├── nova/                   # Compute - VM lifecycle, flavors, keypairs
├── neutron/                # Network - networks, subnets, ports, security groups
├── cinder/                 # Block storage - volumes, snapshots
├── glance/                 # Images - metadata, multi-backend storage
├── placement/              # Placement stub
├── metadata/               # EC2 metadata service
├── database/               # database.DB interface over pgxpool or SQLite, models, migrations, WithTx
├── middleware/             # Auth, logging, CORS, recovery
├── common/                 # Config, errors, BaseURL, scheme, pagination, SQL builder
├── compute/                # Node registry for multi-node coordination
├── console/                # noVNC console tokens (SPEC-021)
├── health/                 # Health/readiness endpoints
└── teardown/               # SPEC-010 release teardown

pkg/                        # Public/reusable packages
├── hypervisor/             # libvirt abstraction (stub + real modes)
├── networking/             # netlink, VXLAN, port firewall (security groups)
├── storage/                # Storage backends (Ceph RBD, S3, local)
├── cache/                  # Caching
└── paths/                  # state_path resolution (node-local state root)

test/                       # Test suites
├── contract/               # gophercloud contract tests (per-service subdirs)
├── terraform/              # Terraform provider conformance
└── *.sh                    # Bash integration suites (OpenStack CLI + jq)
```

### Key Architectural Patterns

**Service Mode Pattern**: Each service (Nova, Neutron, Cinder, Glance) supports multiple modes:
- `stub`: Returns fake data, no external dependencies (default for development)
- `real`: Full implementation with external dependencies (libvirt, Ceph, etc.)
- Mode is configured via YAML (`libvirt_mode`, `networking_mode`, `storage_mode`)
- Check mode via `libvirtMode` or `networkingMode` fields in service structs

**Multi-backend Storage Pattern** (Cinder/Glance):
- **Cinder**: `stub`, `local`, `rbd`, `local,rbd` only. S3 is **not** a Cinder backend.
- **Glance**: `stub`, `local`, `rbd`, `s3`, `local,rbd`, `local,s3` only. `rbd,s3` is **rejected at startup** (Glance has no RBD backend, so the S3 replica would never be written).
- Storage modes are specified as comma-separated strings; the first backend is primary, subsequent ones are fallback
- Implemented in `pkg/storage/` with `ImageStore` and backend-specific implementations; see `docs/STORAGE_MODES.md` for the authoritative matrix

**Synchronous Operations**:
- All API operations complete before returning (no async state machines)
- VM creation: `DomainDefineXML()` + `DomainCreate()` in single API call
- Database updates happen immediately, no queues

**JWT Authentication**:
- Tokens generated by Keystone (`internal/keystone/auth.go`)
- All services except metadata use `middleware.AuthMiddleware()`
- Token contains `user_id`, `project_id`, `roles` for authorization
- No token database - tokens are stateless (HMAC-SHA256 signed)
- **Two scope kinds exist and only two**: project-scoped and explicitly unscoped. A request for a
  **domain** scope is refused with `400` naming it (SPEC-023) — Lightstack's role assignments bind a user
  to a role within a *project*, so there is no domain-level grant to read. Note this is the
  top-level `scope.domain`; the `scope.project.domain` qualifier every client sends is unaffected.

**Project Isolation**:
- All resources scoped by `project_id` from JWT token
- Per-network L2 isolation comes from one Linux bridge per network, **not** from a namespace per
  project, and no bridge holds an address. Nothing creates per-project namespaces (`light-ns-<project>`)
  any more; `NetworkNamespaceManager` survives only so teardown can reclaim what older deployments left
  behind. Bridges, the guests' TAPs (libvirt's, `tap<port id[:11]>`) and the VXLAN devices live in the
  namespace Lightstack itself runs in, because libvirt has to reach them there (SPEC-024 F10). One
  **network node** (`neutron.network_node`; without VXLAN every node is its own) holds every router in a
  `qrouter-<id>` namespace — floating-IP NAT, port forwardings, SNAT — and each network's DHCP and
  metadata in a `qdhcp-<network>` namespace (SPEC-033). Every port is firewalled on the node it is
  bound to (`binding:host_id`) by its own chains, `ls-i`/`ls-o`/`ls-s`, as upstream's iptables driver,
  in `iptables` and `ebpf` mode alike (SPEC-033 FR-041, FR-047). `BridgeManager` and
  `VXLANManager.AttachToBridge` take **no namespace argument** — do not add one back
- Database queries auto-filter by `project_id`
- **Except for the administrative override** (SPEC-023): a caller holding the `admin` role may act
  on any project's *server*, matching upstream Nova's `admin_or_owner` default. Creation is not
  overridable, and a server addressed by **name** never resolves outside the caller's own project —
  Lightstack accepts a name where upstream accepts only a UUID, so a shared name must not become a way to
  reach the wrong tenant's server.
- Compute listings never widen implicitly. `?all_tenants` is the opt-in, administrators only; a
  non-administrator passing it is silently ignored, not refused. Networking API listings follow
  upstream instead: an administrator's list every project's resources, `project_id`/`tenant_id`
  narrowing them, and an administrator may show, update and delete any project's resource by id;
  names still resolve in the caller's own project only (SPEC-033 FR-057, FR-058).
- Surfaces belonging to the **deployment** rather than to a project — host aggregates, the
  deployment-wide migration list, the aggregate usage report — are administrator-only. They have no
  `project_id` to filter on, so they take a role gate instead of a scoping predicate.
- Use `common.HasRole` / `common.RoleAdmin` for the role check and `nova.targetInstance` for the
  server lookup; do not re-implement either.
- A security group named by id may be any group the caller can see — an administrator's, any
  project's, as upstream. A group named by name in a server action resolves in the server's project,
  administrators included (constitution register, entry 5).

**Dependency Injection Pattern**: Every database-using service receives the process's one `database.DB` as the first parameter of its constructor, for example `nova.NewService(pool, libvirtURI, libvirtMode, cache)` in `internal/nova/handlers.go`. Handlers query through it with `svc.pool.Query(ctx, ...)`. Package-level helpers take it as a parameter, e.g. `database.WithTx(ctx, pool, fn)`. There is no process-wide handle. Tests hand services a database of their own (see `internal/keystone/pool_injection_test.go`). See ADR-001 and ADR-003.

**Two database backends** (SPEC-028, ADR-003): `database.DB` is an interface over the method set the code calls on pgx, with a PostgreSQL implementation (pgxpool, unchanged) and a SQLite one (`modernc.org/sqlite`, pure Go). `database.url`'s scheme picks one at startup — `postgres://…` or `sqlite:///absolute/path`; SQLite serves a single node only (VXLAN is refused). Write SQL in PostgreSQL syntax from the set `internal/database`'s package documentation lists; SQLite translates casts, `= ANY($n)`, `LIMIT NULL`, `FOR UPDATE` and `~`, and `TestSQLConstructs` fails the build on anything only PostgreSQL runs (jsonb operators, `ARRAY_AGG`, `DISTINCT ON`, `CURRENT_TIMESTAMP`, …). Never hold a transaction across storage, libvirt, network or HTTP work: on SQLite one transaction holds the whole file. Volume and snapshot creates reserve their row, do the backing work outside, then finalise. A request that changes real-mode network state stores the change, has the node that holds that state apply it — the network node for routers, DHCP and floating IPs, the port's bound node for its firewall chains, asked through a synchronous one-second call when that is another node — and undoes exactly its own change, compare-and-set, if that fails; a deletion removes the host state before its record and re-applies it on failure. The network reconciler re-asserts what the records hold and removes Lightstack's state they no longer hold (constitution v1.6.0, Article II).

## Operating Modes

### Stub Mode (Development - Default)
Safe for macOS and non-Linux systems. No external dependencies required.

**Nova stub mode**:
- Returns fake VM instances, no actual VMs created
- Check: `svc.libvirtMode == "stub"`. A nil `svc.vmManager` means no hypervisor was wired in (stub-mode
  tests) — never real mode
- VMs tracked in database only

**Neutron stub mode**:
- Returns network objects without creating namespaces/bridges
- No iptables rules or actual networking

**Cinder/Glance stub mode**:
- Tracks volumes/images in database only
- No actual storage operations

### Real Mode (Production)
Requires Linux with appropriate dependencies.

**Nova real mode** (`libvirt_mode: real`):
- Requires libvirt + KVM on Linux
- Creates actual VMs via `github.com/digitalocean/go-libvirt`
- XML templates in `pkg/hypervisor/xml_template.go`
- Never falls back to stub (Constitution IV, v1.5.0): an unreachable libvirt is an outage, so the operations
  that need it fail, never return fake data

**Neutron real mode** (`networking_mode: iptables` or `ebpf`):
- Requires Linux with network namespaces, `iptables`/`ip6tables` with their `-save`/`-restore`, and
  `br_netfilter`: Lightstack loads it and sets `net.bridge.bridge-nf-call-ip(6)tables` at start, and
  readiness fails, naming `bridge-netfilter`, while they do not hold
- Uses `github.com/vishvananda/netlink` for bridges and VXLAN devices, and `ip`, `iptables-restore`
  and `ip6tables-restore` through a command runner bounded at one second per command for the router
  and DHCP namespaces and the port firewall (`pkg/networking/router_namespace.go`,
  `dhcp_namespace.go`, `port_firewall.go`)
- The port firewall enforces security groups in both modes; the eBPF filter is not wired
  (`docs/EBPF_STATUS.md`)

**Cinder/Glance real mode** (`storage_mode` varies by service):
- **Cinder** (`local`, `rbd`, or `local,rbd`):
  - `local`: Host filesystem storage (node-local, under the `state_path` root)
  - `rbd`: Ceph RBD via `github.com/ceph/go-ceph`
- **Glance** (`local`, `rbd`, `s3`, `local,rbd`, or `local,s3`):
  - `local`: Host filesystem storage (node-local, under the `state_path` root)
  - `rbd`: Ceph RBD via `github.com/ceph/go-ceph`
  - `s3`: AWS S3/MinIO/Ceph RGW via `github.com/aws/aws-sdk-go-v2` (Glance only; `rbd,s3` is rejected at startup)

## Database Schema

77 tables, `applied_migrations` among them, the same on PostgreSQL and SQLite (`TestSchemaParity` proves it). Key tables:

- **users**: User credentials (bcrypt hashed passwords)
- **projects**, **domains**, **roles**, **role_assignments**: Identity and RBAC
- **instances**: VM instances (linked to flavors, images)
- **flavors**: VM flavor definitions
- **networks**, **subnets**, **ports**, **security_groups**: Network topology
- **volumes**, **snapshots**: Block storage
- **images**: Image metadata (data in storage backend)
- **keypairs**: SSH public keys
- **compute_nodes**: Multi-node registry for VXLAN coordination

Migrations live in `migrations/`, one folder for both backends. Each backend reads it through a view in which `.postgres`/`.sqlite` files are that backend's own and replace the plain file of their number. Both backends start at a generated baseline, `001` (SPEC-032 squashed the 85 earlier migrations into it; they survive only as the generators' input in `internal/database/testdata/pre-squash/`). After it comes one release migration per release, `NNN_v<semver>`. A schema change is a **fragment** in `migrations/next/` (`make migration-fragment`), never a hand-numbered file. The view assembles the fragments into the open release migration, and `make migrations-freeze` freezes them when a release is cut. Numbered files are immutable once on `main`, and CI enforces it. Every migration records its checksum in `applied_migrations`. A database that applied an earlier state of its version, or that predates the squash, is refused with the way out: recreate it. The server applies migrations at startup; `lightstack-migrate` and `make migrate` apply them by hand. Rules and conventions: `migrations/README.md`.

## Testing Guidelines

### Unit Tests
- Located alongside source files as `*_test.go`
- DB-backed unit tests connect to the database in `LIGHTSTACK_TEST_DB_URL` (see `internal/database/dbtest` for the TestMain pattern); they skip when it is unset
- Test mode detection logic (stub vs real)

### Contract Tests (`test/contract/`)
- Go tests using gophercloud (pinned v1.14.1) as a stand-in for any OpenStack client
- Require a running Lightstack (start the compose stack or `make run` first)
- **Every API-surface change needs a contract test here** — this is the SPEC-000 compliance gate CI runs

### Integration Tests
Bash scripts in `test/` that:
1. Start with a running Lightstack (compose stack or `make run`)
2. Use OpenStack CLI (`openstack` command) to test workflows
3. Verify responses with `jq` for JSON parsing
4. Clean up resources

**Common test patterns:**
```bash
# Authenticate
openstack token issue

# Test resource lifecycle
openstack server create --flavor m1.small --image cirros test-vm
openstack server show test-vm -f json | jq -r '.status'
openstack server delete test-vm
```

### Running Tests
- Integration tests require Lightstack to be running: `docker compose up -d` or `make run`
- Tests use environment variables from `.env` or `~/.lightstack-env`
- Quick validation: `./test/quick_test.sh` (runs in ~30 seconds)
- Database-backed unit tests run on the backend `LIGHTSTACK_TEST_DB_URL` selects: `postgres://lightstack:secret@localhost:5432/lightstack_test?sslmode=disable` (`make db-up`, then create `lightstack_test` once) or `sqlite:///tmp/ls-test/t.db` (each package gets a fresh file of its own beside it). CI runs both

### Test-First Development (Constitution, Development Workflow)
When implementing new features:
1. **Write tests first** - Create `*_test.go` files / contract tests
2. **Confirm RED** - Tests must fail initially
3. **Implement** - Write code to make tests pass (GREEN)
4. **Refactor** - Clean up while keeping tests green

## Configuration

Configuration loaded from `config/lightstack.yaml` (or via `--config` flag).

**Critical settings:**
- `database.url`: `postgres://…` (PostgreSQL) or `sqlite:///absolute/path/lightstack.db` (single-node SQLite)
- `keystone.jwt_secret`: MUST change in production (security critical)
- `keystone.admin_password`: overrides the seeded `admin`/`secret` default — set it for any exposed deployment
- `nova.libvirt_mode`: `stub` (dev) or `real` (prod)
- `neutron.networking_mode`: `stub`, `iptables`, or `ebpf`
- `cinder.storage_mode`: `stub`, `local`, `rbd`, or `local,rbd` (Cinder has no S3 backend)
- `glance.storage_mode`: `stub`, `local`, `rbd`, `s3`, `local,rbd`, or `local,s3` (`rbd,s3` is rejected at startup)
- `state_path`: node-local state root (default `/var/lib/lightstack`; resolved via `pkg/paths`)

**Dead config — do not rely on it**: the `rate_limiting.*` block (`enabled`, `auth_rate`, `api_rate`, …) appears in `config/lightstack.yaml` and in ADR-002's design, but **no code reads it** — there is no `RateLimiting` field in the `Config` struct (`internal/common/config.go`) and no rate-limiting middleware. Treat it as unimplemented until a spec lands it.

**Multi-node VXLAN** (advanced):
- Set `neutron.vxlan_enabled: true`
- Configure `compute.node_id` and `compute.tunnel_ip`
- Enables cross-node VM networking via VXLAN overlay

### Default Credentials
Seed data creates:
- **User**: `admin`
- **Password**: `secret`
- **Project**: `default`

*Change these in production environments.* (Setting `keystone.admin_password` neutralizes the seeded default.)

## Common Patterns and Idioms

### Commit Messages
Follow conventional commits format:
```
<type>(<scope>): <description>

[optional body]

Signed-off-by: Name <name@sap.com>
```

**Types**: `feat`, `fix`, `refactor`, `docs`, `test`, `chore`

**DCO**: every commit must carry the `Signed-off-by:` trailer (`git commit -s`); CI's "SAP Sign-off Check" job enforces an `@sap.com` address on every PR commit.

**Examples**:
- `feat(glance): add S3 backend support for image storage`
- `fix(nova): correct power_state in server detail response`
- `refactor(cinder): simplify volume attachment logic`

### Error Handling
```go
// Always wrap errors with context
if err != nil {
    return fmt.Errorf("failed to create volume: %w", err)
}

// Use helper functions for HTTP errors (internal/common/error_helpers.go)
return common.HandleError(c, err)
```

### Database Queries
```go
// Always use context, the service's injected database.DB, and placeholders
ctx := c.Request.Context()
err := svc.pool.QueryRow(ctx,
    "SELECT id FROM instances WHERE project_id = $1",
    projectID,
).Scan(&instanceID)
if errors.Is(err, database.ErrNoRows) { /* not found — on either backend */ }
// Bind times as time.Time, JSON as maps/structs, lists as []string; classify failures with
// database.IsUniqueViolation and friends, never by driver error codes.
```

### Mode Detection
```go
// Nova: check the configured mode. A nil vmManager means no hypervisor was wired in
// (stub-mode tests); real mode never falls back to stub (Constitution IV, v1.5.0).
if svc.libvirtMode == "stub" {
    // Stub mode: return fake data
}

// Neutron: Check networkingMode
if svc.networkingMode == "stub" {
    // Stub mode: skip netlink operations
}
```

### Microversion Negotiation (Nova)
Nova supports OpenStack microversions. Check request header:
```go
requestedVersion := c.GetHeader("OpenStack-API-Version")
if requestedVersion == "" {
    requestedVersion = c.GetHeader("X-OpenStack-Nova-API-Version")
}
```

## Important Notes

### Security Considerations
- Never commit production JWT secrets or any credentials
- Database passwords should use environment variables in production
- Token TTL default is 24h (configurable)
- Tenant isolation and admin-only surfaces are security-critical — see SPEC-022 (`docs/specs/022-project-tenant-isolation/`) and SPEC-023 (`docs/specs/023-tenant-scoping-authz/`)

### Backwards Compatibility
- All API endpoints must maintain OpenStack API compatibility
- Breaking API changes require OpenStack microversion bumps
- Horizon dashboard compatibility is tested in `test/horizon_compat_test.sh`

### Performance
- Database connection pool default: 20 connections
- libvirt timeouts: 1 second for fail-fast
- Native Ceph RBD: 1-second connection setup; 10-second monitor/OSD operation timeouts

### Platform Support
- **macOS**: Stub mode only (no libvirt/KVM)
- **Linux**: All modes supported
- **Windows**: Not tested, likely stub mode only

## Troubleshooting Development Issues

**"Failed to connect to libvirt"**: Use stub mode on macOS or ensure libvirt is running on Linux
**"Network namespace not found"**: Requires root/sudo on Linux, use stub mode otherwise
**"Database connection failed"**: Check PostgreSQL is running and connection string is correct; for SQLite, that the path is absolute and its directory writable
**"Token validation failed"**: Ensure `jwt_secret` matches between Keystone and other services

## Where to Look Next

- `README.md` / `STATUS.md` / `ROADMAP.md` — project status and direction
- `docs/CONTRIBUTING.md` — contribution process
- `docs/specs/README.md` and `docs/specs/NNN-*/` — feature specifications
- `docs/adr/` — architecture decision records
- `docs/review/` — comprehensive review reports
- `CHANGELOG.md` — user-visible changes per release

## Active Technologies
- Go 1.26 + Gin (HTTP framework), pgx (PostgreSQL driver), gophercloud (contract testing), go-libvirt (hypervisor), netlink (networking) (002-horizon-full-compatibility)
- PostgreSQL 18 (primary database) (002-horizon-full-compatibility)
- 007-helm-prereqs-bootstrap-catalog: admin-password bootstrap (bcrypt, `internal/keystone`) + `LIGHTSTACK_ENDPOINT_SCHEME` catalog scheme — no new dependencies, no schema change
- 009-single-node-real-mode: real-mode single node — per-instance qcow2 overlay over a raw base, startup+periodic network reconciler, metadata/cloud-init reachability + `user_data`, north-south (reuse router NAT), block storage (sync attach + boot-from-volume). No new Go deps; image adds `qemu-img`+`genisoimage`; migration 060 (`volumes.source_image_id`); node-local data under `/var/lib/lightstack`.
- 011-ensure-storage-subdirs: real-mode node-local storage subdirs guaranteed to exist — Glance creates its canonical `/var/lib/lightstack/images` (drops the `~/.lightstack` fallback; matches `ceph.go`) + chart initContainer pre-creates all subdirs on the `host-storage` hostPath. No new Go/chart deps, no schema change.
- Helm 3.12+ chart (Go `text/template`); JSON Schema **draft-07**; Markdown docs. No Go code changes. + Helm's built-in `values.schema.json` validation + release-status/pod-readiness reporting; the **helm-unittest** plugin (existing harness). No new Go modules, no chart dependencies. (012-integration-contract)
- N/A — the external PostgreSQL is the product's and is untouched; this feature adds no schema or migration. (012-integration-contract)
- Go 1.26 + Gin (HTTP), pgx/pgxpool (existing `database.HealthCheck`). **No new Go modules.** Chart: Helm 3.12+, JSON Schema draft-07, helm-unittest (existing harness) — no new chart deps. (013-readiness-liveness-probes)
- External PostgreSQL — **no schema, no migration, no persisted data** (readiness is a live `Ping`). (013-readiness-liveness-probes)
- 014-ceph-rgw-s3-backend: Ceph RGW (S3) as Glance backend (validate + implement) + tenant object storage. Existing aws-sdk-go-v2 with a custom `http.Client` (CA pool + connect/first-byte transport timeouts; body streams, no total cap); stdlib `crypto/hmac`+`sha256` for server-side S3 SigV4/SigV2 verification; OpenStack EC2-credentials API reusing the `credentials` table (+ `access_key` col); Nova lazy fetch-on-boot via `storage.EnsureLocalBase` (+ checksum-on-upload, node-local base reclaim). Migration 062 (`credentials.access_key` + `s3` catalog seed); RGW `implicit tenants=s3`. No new Go modules.
- Go 1.26 (module targets 1.21+) + gin-gonic/gin v1.12.0 (HTTP), google/uuid v1.6.0 (`uuid.Validate` — already imported), jackc/pgx/v5 v5.10.0 (`pgx.ErrNoRows`). No new modules. (015-identity-uuid-404)
- PostgreSQL — **no schema change, no migration** (identity id columns stay `uuid`). (015-identity-uuid-404)
- 026-rename-to-lightstack: product rename to `lightstack` across 6,749 occurrences / 482 files / 51 paths. Go 1.26.2, **no dependency change**. Module path becomes `github.com/cobaltcore-dev/lightstack`, matching the repository. Case by role: `Lightstack` prose, `lightstack` identifiers/paths, `LIGHTSTACK_` for the 77 env vars. Three hand-written exceptions: iptables chain prefixes → `LS-SG-`/`LS-NSI-` (the full name overflows the 28-char budget), the catalog host token (migration `052` + `auth.go:684,686` must move together), and the acceptance check written as a character class so it does not match itself. No new tests — verification is the acceptance check plus manual checks.
- PostgreSQL — **no schema change, no new migration**; migration `052` edited in place (five `endpoints.url` rows). Nothing is deployed. (026-rename-to-lightstack)
- Go 1.26 (module targets 1.21+) + gin-gonic/gin (HTTP), jackc/pgx/v5 + pgxpool (PostgreSQL); **no new modules** (017-nova-server-detail-readback)
- PostgreSQL — new migration `063` adds `instances.key_name` (nullable `VARCHAR(255)`); reuses `server_security_groups` (migration 049) and the Neutron `security_groups` table for name→id resolution (017-nova-server-detail-readback)
- No product code. Verification tooling only — Helm 3.12+ (new verification chart; existing `charts/lightstack`), Bash + `python-openstackclient` + `curl` (existing `test/horizon_*.sh`), and the unmodified upstream kolla Horizon image (Flamingo 2025.2, Python/Django — config-only, never patched). + docker-compose (stub pass); k3s (root/privileged) + `charts/lightstack` in real mode; minikube + Rook/Ceph exposing an RGW (S3) endpoint; a new verification Horizon chart (kolla image + `horizon-config` ConfigMap + memcached + `bonigarcia/novnc`). (018-horizon-dashboard-verification)
- No schema change, no migration. Real-mode backends: node-local `/var/lib/lightstack` (VM disks, volumes), Ceph **RGW/S3** for Glance images. External PostgreSQL unchanged. **RBD not used.** (018-horizon-dashboard-verification)
- Go 1.26 (module targets 1.21+) + gin-gonic/gin (HTTP), jackc/pgx/v5 + pgxpool (PostgreSQL); `google/uuid`. **No new modules.** (019-horizon-compat-api-fixes)
- External PostgreSQL. **One** new migration `064_fix_cinder_volume_alias_localhost` (reseeds the `volume` alias `…015` endpoint URL only; s3 `…016` is config-overridden by `BuildServiceCatalog` and deliberately untouched). F9 reuses the existing `volumes.volume_type` column (migration `016`); F4 and F6 add **no** columns. (019-horizon-compat-api-fixes)
- Go 1.26 (module targets 1.21+) + gin-gonic/gin (HTTP), jackc/pgx/v5 + pgxpool (PostgreSQL). **No new modules.** (020-horizon-create-ui-enablement)
- External PostgreSQL. **No migration, no schema change** — reuses `quotas` (migration `007`, row-per-resource, `project_id UUID NOT NULL REFERENCES projects(id)`) and `cinder_quotas` (migration `039`). Neutron has no quota table and does not gain one (limits stay code defaults; usage is counted live). (020-horizon-create-ui-enablement)
- Go 1.26 (module targets 1.21+) + jackc/pgx/v5 + pgxpool (already a dependency), gin-gonic/gin. **No new modules.** (027-database-pool-injection)
- PostgreSQL. **No schema change, no migration.** The pool configuration from `lightstack.yaml` is unchanged. (027-database-pool-injection)
- Go 1.26 (module targets 1.21+) + gin-gonic/gin, jackc/pgx/v5 + pgxpool, digitalocean/go-libvirt (`DomainGetXMLDesc`, `DomainLookupByUUID` → `Domain.ID`, `ConnectGetCapabilities`, all present in the pinned revision `v0.0.0-20260609165003-6254771e63a8`), `encoding/xml`. **No new Go modules.** (021-real-novnc-console)
- PostgreSQL, migration `065_console_auth_tokens`. It is edited in place: nothing is deployed, and test databases are recreated. This amendment adds `domain_id`. Node-local: `<state_path>/console-tokens/` (the projection) and `<state_path>/console-sockets/` (QEMU-owned, 0750, sockets only). (021-real-novnc-console)
- Go 1.26 (module targets 1.21+) + `gin-gonic/gin` (HTTP), `jackc/pgx/v5` + `pgxpool` (PostgreSQL). **No new modules.** (022-project-tenant-isolation)
- External PostgreSQL. **One migration**, `072_groups_domain_id_uuid`: `groups.domain_id` (a `VARCHAR` with no foreign key since `010`) becomes `UUID NOT NULL REFERENCES domains(id)`, alias rows normalised, anything ambiguous stops the migration. Every other fix is behavioural. (022-project-tenant-isolation)
- Go 1.26 (repo pins `go 1.26`; Constitution requires 1.21+) + Gin (HTTP), pgx/pgxpool (PostgreSQL), golang-jwt/v5. **No new modules.** Contract tests use the already-pinned `gophercloud v1.14.1`. (023-tenant-scoping-authz)
- PostgreSQL — **no schema change, no migration**. `instance_actions.project_id` is already `UUID NOT NULL`; the change is which value is written to it. (023-tenant-scoping-authz)
- Go 1.26 (module targets 1.21+) + `gin-gonic/gin` (HTTP), `jackc/pgx/v5` + `pgxpool` (PostgreSQL), `vishvananda/netlink` (real-mode bridge/TAP), `google/uuid`. **No new modules.** (024-neutron-api-fidelity-realmode)
- External PostgreSQL. **One** migration `066_neutron_external_networks` adds `networks.external BOOLEAN NOT NULL DEFAULT false` (reversible). The other five defects need no schema change — `subnets.gateway_ip` and `security_group_rules.port_range_min/max` are already nullable; the API just refuses to produce those states. (024-neutron-api-fidelity-realmode)
- Go 1.26 (module targets 1.21+) + `gin-gonic/gin` (HTTP), `jackc/pgx/v5` + `pgxpool` (PostgreSQL), `digitalocean/go-libvirt`, `google/uuid`. **No new modules.** (025-nova-gaps-client-discovery)
- External PostgreSQL. **Two** reversible migrations: `067_instance_fault` (`instances.fault_code`/`fault_message`/`fault_created`, nullable — makes a failed boot readable as upstream's `fault` object) and `068_instance_actions_time_index` (index on `instance_actions(start_time)` for the retention sweep). Two new `NovaConfig` settings: `state_reconcile_interval` (30s) and `instance_action_retention` (90d). (025-nova-gaps-client-discovery)
- Go 1.26 (module targets 1.21+) + `gin-gonic/gin` (HTTP), `jackc/pgx/v5` + `pgxpool` (PostgreSQL), `google/uuid`. **No new modules.** One new shared helper: a `406 Not Acceptable` constructor in `internal/common/errors.go` (the product has none). (025-followup)
- External PostgreSQL. **No schema change, no migration** — every fix is behavioural. One existing column gains a reader: `snapshots.size_gb`, so the `gigabytes` quota counts volume **and** snapshot size as upstream does. (025-followup)
- Go 1.27.3 + gin, `jackc/pgx/v5` + pgxpool (PostgreSQL implementation, unchanged), **new module `modernc.org/sqlite` v1.60.1** (pure Go, SQLite 3.53.4), golang-migrate v4.19.1 `database/sqlite` + `source/iofs` (028-sqlite-database-layer)
- PostgreSQL (unchanged) **or** one SQLite file chosen by the `database.url` scheme (`sqlite:///abs/path`, WAL, `synchronous=FULL`, 0600). One `migrations/` folder read through a per-backend view; SQLite starts at a generated `073_baseline.sqlite`; migration `074_reservation_node` (`volumes`/`snapshots.reserved_by`) on both (028-sqlite-database-layer)
- Helm 3.12+ chart (Go `text/template` + Sprig); JSON Schema **draft-07** (`values.schema.json`); Go 1.27.3 for the one `internal/teardown` change; Markdown docs. (029-sqlite-chart-compose)
- node-local hostPath SQLite directory at `<realMode.hostStoragePath>/db` (`lightstack.db` + `-wal` + `-shm`), **no PVC**. External PostgreSQL unchanged. **No schema change, no migration, no persisted data owned by the chart.** (029-sqlite-chart-compose)
- Go 1.27.3 (`go.mod`; Constitution requires 1.26+). Markdown docs. (030-sqlite-backup-restore)
- the operator's SQLite database file and a sibling `backups/` directory under the node storage root (`state_path` / `realMode.hostStoragePath`, default `/var/lib/lightstack`). **No schema change, no migration, no persisted data owned by the chart.** PostgreSQL is untouched except the backend-neutral ceiling check. (030-sqlite-backup-restore)
- Go 1.27.3 (`go.mod`; the constitution requires 1.26+). Helm 3.12+ chart templates (Go `text/template` + Sprig), JSON Schema draft-07. Markdown. + `digitalocean/go-libvirt` at the pinned `v0.0.0-20260609165003-6254771e63a8` (`socket.Dialer`, `ConnectToURI`, `Disconnected()`); `golang.org/x/sync/singleflight` (already required, now direct); `gin`; `internal/health`; helm-unittest. **No new module.** (031-realmode-dns-libvirt-fixes)
- nothing new. No database schema change, no migration. Node-local ownership only: `<state_path>/console-sockets` (as today) and `<state_path>/instances/<id>` (now ensured before every launch). (031-realmode-dns-libvirt-fixes)
- Go 1.27.3 (`go.mod`), Bash (CI steps, the immutability check and its test), Markdown. + golang-migrate v4.19.1 (the `iofs` source over the per-backend view, the PostgreSQL driver over lib/pq, the SQLite driver), `jackc/pgx/v5` v5.10.0 (the state check; schema introspection in the tests), `modernc.org/sqlite` v1.60.1, `crypto/sha256` (stdlib). **No new modules.** (032-migration-squash-per-release)
- PostgreSQL 18 and SQLite from the one `migrations/` folder, both starting at a generated `001` baseline. A new table `applied_migrations (version, checksum, applied_at)` is created by the baseline on both. On SQLite, four `project_id` columns become NOT NULL (FR-005). No other schema or data change, as FR-004 proves. (032-migration-squash-per-release)
- Go 1.27.3 (`go.mod`). Markdown. + `gin`; `internal/database` over pgx/pgxpool and `modernc.org/sqlite`; `google/uuid`. In real mode: `iptables`/`ip6tables` and their `-restore` from Alpine's `iptables` package, `ip`/`ip netns` from iproute2, BusyBox `modprobe` for `br_netfilter`; the chart mounts the host's `/run/netns` (bidirectional) and `/lib/modules`. `gophercloud` v1.14.1 for contract tests. **No new module.** (033-sg-port-membership)
- PostgreSQL or SQLite, chosen by `database.url`. Migration 084 (pair): `subnet_allocation_pools`, `subnets.pools_stored`, `ports.binding_host_id`, `networks.ct_zone`, `security_groups.revision_number` and `stateful`, one floating IP of a network per fixed IP (a unique index), the seeded `default`'s member rules. `server_security_groups` is retired, not dropped. Migration 085 (pair): group names may repeat, one `default` per project (a partial unique index), and an index on `security_groups (project_id, name)`; its SQLite file runs with foreign keys off. New setting `neutron.network_node` (033-sg-port-membership)
- 034-drop-catalog-cache: the service catalog is no longer cached — `BuildServiceCatalog` reads `services` ⋈ `endpoints` on every token issue and validation, and Keystone holds no cache (`NewAuthService`, `keystone.NewService` and `BuildServiceCatalog` lose their cache parameter). Redis stays for flavors, images and networks. **No new module** (miniredis only in the RED step), no schema change, no migration, no API change.

## Recent Changes
- 034-drop-catalog-cache: plan — remove the catalog cache instead of fixing it (#581's decision). Mostly deletion: cache read/write, `catalogCacheable`, the FR-031a key comments, Keystone's two cache fields and parameters, the dead Redis wiring in two compose files, two docs passages. RED is automated against an in-process Redis and leaves with the cache parameter; a cache-off test of Identity API endpoint writes → next token's catalog stays (SPEC-034 plan)
- 028-sqlite-database-layer: plan — SQLite as a second backend behind a backend-neutral `internal/database` contract whose method sets mirror pgx's, so the 736 call sites change types only. PostgreSQL passes SQL through untouched; SQLite translates casts, `= ANY($n)`, `FOR UPDATE` and the console expiry, registers `now()`/`gen_random_uuid()`/no-op advisory locks, and converts times, JSON, lists and `[]byte` (a STRICT TEXT column refuses BLOBs). Ten rewrite sites, the same for both backends; `name ~` stays a database match (`REGEXP` on SQLite), as upstream's. Cinder creates reserve a `creating` row and build the backing outside any transaction (+ a per-node startup sweep); Nova gains a binding quota recheck under an advisory lock and answers **403** instead of 413 (with FR-036a's 400s, the two API changes). Probe-verified: deferred read-then-write hits `SQLITE_BUSY_SNAPSHOT` (517) → immediate transactions expected (SPEC-028 plan)
- 025-followup: plan — SPEC-025's seven follow-ups (F1–F4, F6–F8), a pseudo-ticket on the same branch, **no new issue**. Same dominant finding as its parent: the shared thing exists and a caller bypasses it (`common.SQLFilter` + identity's filter pattern, `nova.CheckQuota`'s tx+row-lock, `common.BaseURL`'s host precedence, one already-shared quota resolution behind three views). Planning re-derived FR-019 from the code and found **eight** quota call sites across four files where the spec named two — three `INSERT INTO volumes` outside the shared provisioning routine, plus snapshots/backups/extend. Research (Context7, available again) turned up three things clarify could not know: `host` is **role-split** upstream so F7's refusal diverges two-sidedly, image-patch refusals are **403** not 400, and a request with **no** microversion header resolves to upstream's *minimum* where Lightstack uses its *maximum* — a third Article I deviation, pre-existing, which caps US6 to clients that negotiate explicitly. No migration, no new setting; cost sits in negative tests (every defect answers 2xx today) (SPEC-025-followup plan)
- 025-nova-gaps-client-discovery: plan — ten defects in two families (discovery self-links + compute answers that look successful). Dominant finding: **the right shape already exists and one caller ignores it** — `common.BaseURL` (5 services bypass it), `nova.targetInstance` (the action table already passes the resolved id; 17 handlers discard it and re-read the raw param), two accepted reconcilers to copy, and both halves of boot-from-volume. So: broad but shallow, **no new Go modules**, 2 small reversible migrations. Genuinely new: the self-heal of a missing libvirt guest (rebuildable from stored state — the blocker is that the `VMSpec` assembly is inline in a goroutine) and an upstream `fault` field. **B12's root cause stays open on purpose** — the chosen fix is correct whatever it turns out to be (SPEC-025 plan)
- 024-neutron-api-fidelity-realmode: plan — six Neutron defects (B6/B9/B10/B11/F10/F11). B10 is **one** change, not 244: every error path already funnels through `common.SendError`, so marking the Neutron route group converts handlers, auth middleware, panic recovery, unrouted-404 and 405 together. F10 = TAP moves to the **root** namespace (bridge, dnsmasq and SNAT are already there) + stub attach stops trusting a process-local map. B11 = honour a named project for admins, `400` otherwise (upstream `neutron_lib` rule, deliberately unlike #549's compute refusal). F11 = migration `066` + external as a **third** visibility disjunct (not requiring `shared`), with pre-existing gateways grandfathered (SPEC-024 plan)
- 023-tenant-scoping-authz: plan — finish applying the admin override across compute's server operations (upstream `admin_or_owner`, creation excluded) + `all_tenants` opt-in; refuse domain-scoped auth with `400` instead of `201`-with-nothing; close the `os-simple-tenant-usage` cross-tenant leak; honour query filters on 6 identity collections. No new deps, no schema change, no migration (SPEC-023 plan)
- 027-database-pool-injection: plan — remove the process-wide database handle. Every database-using constructor takes the `*pgxpool.Pool` first, and the 20 package-level helpers take it as a parameter. `WithTx(ctx, pool, fn)`. One commit, no API or schema change (SPEC-027 plan)
- 026-rename-to-lightstack: plan — staged rename (8 stages, gates green per stage); spec dir stays **untracked** (it cannot shed its own 70 occurrences); real-mode host validation mandatory (stub mode never reaches the chain namer or the state root) (SPEC-026 plan)
- 014-ceph-rgw-s3-backend: plan — RGW/S3 Glance backend (validate + boot lazy-fetch / timeout rework / TLS-CA) + tenant object storage (EC2-creds API + public self-validating `/v3/s3tokens` + `implicit tenants=s3`); migration 062 (`credentials.access_key` + `s3` catalog) (SPEC-014 plan)
- 011-ensure-storage-subdirs: fix real-mode storage-subdir gap (cloud-storage#510) — Glance no longer falls back to `~/.lightstack`; chart initContainer pre-creates node-local subdirs (SPEC-011 plan)
- v0.7.0 planning: Database DI (ADR-001), rate limiting (ADR-002), Terraform conformance, CI linting, Cinder route redirect, pagination standardization (SPEC-006)
- 002-horizon-full-compatibility: Added Go 1.26 + Gin (HTTP framework), pgx (PostgreSQL driver), gophercloud (contract testing), go-libvirt (hypervisor), netlink (networking)
- 009-single-node-real-mode: real-mode VM disk/network/metadata/north-south + block storage on a single node (SPEC-009 plan)

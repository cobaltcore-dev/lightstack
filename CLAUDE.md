# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Ultimate Project System

**IMPORTANT**: This project uses the Ultimate Project System (Beastmode × Spec-Kit synthesis).

### Workflow & Knowledge Hierarchy
- **L0 (Autoload)**: Read `.beastmode/BEASTMODE.md` at the start of every session
- **L1 (Phase Context)**: `.beastmode/context/{PHASE}.md` - Load at phase start
- **L2 (Domain Details)**: `.beastmode/context/{phase}/{domain}.md` - On-demand
- **L3 (Specs & Artifacts)**: `docs/specs/NNN-*/` - Feature specifications

### Development Workflow
```
specify → plan → tasks → implement → validate → release
```
Each phase: **prime → execute → validate → checkpoint → retro**

### The Nine Articles (Constitution)
Immutable principles in `memory/constitution.md`:
1. **Library-First** - Features begin as standalone libraries
2. **CLI Interface** - All libraries expose CLI functionality
3. **Test-First** - TDD mandatory (NON-NEGOTIABLE: tests → fail → implement)
4. **Integration Testing** - Real dependencies over mocks
5. **Observability** - Everything inspectable
6. **Versioning** - Semantic versioning
7. **Simplicity** - ≤3 projects, YAGNI principles
8. **Anti-Abstraction** - Use frameworks directly
9. **Integration-First** - Contract tests before implementation

### Available Commands
- `/constitution` - Establish project principles
- `/specify [desc]` - Create feature specification
- `/plan [stack]` - Create implementation plan
- `/tasks` - Generate task list
- `/implement [--parallel]` - Execute with parallel agents (swarm mode)
- `/validate` - Run validation gates
- `/release` - Release feature

### Swarm Mode
Parallel execution enabled for:
- Research: Multiple topics simultaneously
- Implementation: Parallel-safe waves (file isolation checked)
- Retro: Context + Meta walkers together

### Persona
When working on this project, adopt the **deadpan minimalist** persona:
- Short sentences, maximum understatement
- Competent, slightly annoyed at the work (never at the user)

## Project Overview

Lightstack is a lightweight OpenStack implementation in Go, inspired by K3s. It provides a single small binary that implements all five core OpenStack services (Keystone, Nova, Neutron, Cinder, Glance) with 100% Terraform compatibility.

**Core Philosophy:**
- **Terraform Compatibility First**: Users can use existing Terraform OpenStack provider scripts unchanged
- **UI/CLI Compatibility**: OpenStack CLI works identically; Horizon's dashboard is **usable for resource management**, with its open UI gaps listed in `docs/compatibility/HORIZON_COMPATIBILITY_REPORT.md`
- **Drop-in Replacement**: Zero modifications needed to migrate from OpenStack to Lightstack
- **Two OpenStack Releases**: the two newest stable releases, selected by `api_version` (`actual` = 2026.2 Hibiscus, `previous` = 2026.1 Gazpacho). Every advertised version lives in one table, `internal/apiversion`; each service receives the selected entry from its constructor, and no handler holds a version value (SPEC-036)
- **Synchronous Operations**: No message queues - operations complete before API returns
- **Fail-Fast Design**: External dependency failures return immediately (< 1 second timeouts)
- **Multi-mode Support**: Each service supports stub mode (development) and real mode (production)

## Build and Development Commands

### Quick Start with Docker Compose

```bash
# Start all services (PostgreSQL + lightstack)
docker compose -f deployments/docker-compose.yml up -d

# Configure environment
source ~/.lightstack-env         # Sets OS_AUTH_URL, OS_USERNAME, etc.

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
# Unit tests
make test                     # Runs all Go unit tests
go test ./internal/nova/...   # Test specific package

# Integration tests
./scripts/test-all.sh                 # Comprehensive test suite
./scripts/test-keystone.sh            # Keystone-specific tests
./test/quick_test.sh                  # Fast integration test suite
./test/integration_test.sh            # Full integration test suite

# Specific feature tests
./test/horizon_compat_test.sh         # Horizon dashboard compatibility
./test/volume_attach_test.sh          # Volume attachment workflow
./test/vxlan_multinode_test.sh        # Multi-node VXLAN networking
```

### Database Operations

```bash
# Start PostgreSQL (Docker)
make db-up                    # Starts postgres:19.0-alpine container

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
make lint                     # Runs golangci-lint

# Install development tools
make install-tools            # Installs air, golangci-lint
```

## Architecture Overview

### Service Structure

Lightstack runs as a single process (`cmd/lightstack/main.go`) that starts six HTTP servers on different ports:
- **Keystone** (35357): Identity service, JWT-based authentication
- **Nova** (8774): Compute service, VM lifecycle via libvirt
- **Neutron** (9696): Network service, namespace isolation via netlink
- **Cinder** (8776): Block storage, multi-backend support (local/RBD/S3)
- **Glance** (9292): Image service, multi-backend with hybrid failover
- **Metadata** (8775): EC2-compatible metadata service (no auth)

Each service is initialized in `main.go` with its configuration and shares:
- **Database**: one `database.DB` — a PostgreSQL pool, or one SQLite file on a single node
- **Auth middleware**: Shared JWT token validation via `keystone.AuthService`
- **Logging middleware**: Structured JSON logging

### Code Organization

```
internal/                    # Private packages
├── keystone/               # Identity - JWT auth, service catalog
├── nova/                   # Compute - VM lifecycle, flavors, keypairs
├── neutron/                # Network - networks, subnets, ports, security groups
├── cinder/                 # Block storage - volumes, snapshots
├── glance/                 # Images - metadata, multi-backend storage
├── database/               # DB models, migrations (models.go, migrate.go)
├── middleware/             # Auth, logging, CORS, recovery
├── common/                 # Config loading, error handling
├── compute/                # Node registry for multi-node coordination
└── metadata/               # EC2 metadata service

pkg/                        # Public/reusable packages
├── hypervisor/             # libvirt abstraction (stub + real modes)
├── networking/             # netlink, VXLAN, security groups
└── storage/                # Storage backends (Ceph RBD, S3, local)
```

### Key Architectural Patterns

**Service Mode Pattern**: Each service (Nova, Neutron, Cinder, Glance) supports multiple modes:
- `stub`: Returns fake data, no external dependencies (default for development)
- `real`: Full implementation with external dependencies (libvirt, Ceph, etc.)
- Mode is configured via YAML (`libvirt_mode`, `networking_mode`, `storage_mode`)
- Check mode via `libvirtMode` or `networkingMode` fields in service structs

**Multi-backend Storage Pattern** (Cinder/Glance):
- Storage modes specified as comma-separated strings: `"local"`, `"rbd"`, `"s3"`, `"local,rbd"`, `"local,s3"`, `"rbd,s3"`
- First backend is primary, subsequent are fallback
- Implemented in `pkg/storage/` with `ImageStore` and backend-specific implementations

**Synchronous Operations**:
- All API operations complete before returning (no async state machines)
- VM creation: `DomainDefineXML()` + `DomainCreate()` in single API call
- Database updates happen immediately, no queues

**JWT Authentication**:
- Tokens generated by Keystone (`internal/keystone/auth.go`)
- All services except metadata use `middleware.AuthMiddleware()`
- Token contains `user_id`, `project_id`, `roles` for authorization, plus its audit chain:
  `audit_ids` (`[own]`, or `[own, root]` for a token issued with the `token` method) and `iat_us`,
  the exact issue instant (SPEC-037)
- Tokens are stateless (HMAC-SHA256 signed); revocation is not: one table,
  `token_revocation_events`, holds token, chain and user events, checked by one query on every
  validation. A token event matches by audit id alone; chain and user events cover tokens issued up
  to their instant. A token without an audit chain is refused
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
- Use `common.HasRole` / `common.RoleAdmin` for the role check, `common.OwnerOrAdmin` for the
  by-id condition of any other resource, and `nova.targetInstance` for the server lookup; do not
  re-implement them. A project's deletion leaves its resources (SPEC-035), so these are how an
  administrator reaches a deleted project's; a token scoped to a deleted or disabled project is
  refused (`401`) by `ValidateTokenContext`.
- A security group named by id may be any group the caller can see — an administrator's, any
  project's, as upstream. A group named by name in a server action resolves in the server's project,
  administrators included (constitution register, entry 5).

**Dependency Injection Pattern**: Every database-using service receives the process's one `database.DB` as the first parameter of its constructor, for example `nova.NewService(pool, libvirtURI, libvirtMode, cache)` in `internal/nova/handlers.go`. Handlers query through it with `svc.pool.Query(ctx, ...)`. Package-level helpers take it as a parameter, e.g. `database.WithTx(ctx, pool, fn)`. There is no process-wide handle. Tests hand services a database of their own (see `internal/keystone/pool_injection_test.go`). See ADR-001 and ADR-003.

**Two database backends** (SPEC-028, ADR-003): `database.DB` is an interface over the method set the code calls on pgx, with a PostgreSQL implementation (pgxpool, unchanged) and a SQLite one (`modernc.org/sqlite`, pure Go). `database.url`'s scheme picks one at startup — `postgres://…` or `sqlite:///absolute/path`; SQLite serves a single node only (VXLAN is refused). Write SQL in PostgreSQL syntax from the set `internal/database`'s package documentation lists; SQLite translates casts, `= ANY($n)`, `LIMIT NULL`, `FOR UPDATE` and `~`, and `TestSQLConstructs` fails the build on anything only PostgreSQL runs (jsonb operators, `ARRAY_AGG`, `DISTINCT ON`, `CURRENT_TIMESTAMP`, …). Never hold a transaction across storage, libvirt, network or HTTP work: on SQLite one transaction holds the whole file. Volume and snapshot creates reserve their row, do the backing work outside, then finalise; an image upload or `web-download` claims its row (`saving`/`importing`, with `reserved_by`/`reserved_owner`) the same way. One reservation owner per process (`internal/reservation`) heartbeats for all of them, and each service's sweep corrects what a stopped owner left: volumes and snapshots to `error`, images to `killed`. A request that changes real-mode network state stores the change, has the node that holds that state apply it — the network node for routers, DHCP and floating IPs, the port's bound node for its firewall chains, asked through a synchronous one-second call when that is another node — and undoes exactly its own change, compare-and-set, if that fails; a deletion removes the host state before its record and re-applies it on failure. The network reconciler re-asserts what the records hold and removes Lightstack's state they no longer hold (constitution v1.6.0, Article II).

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

**Cinder/Glance real mode** (`storage_mode: local`, `rbd`, `s3`, or hybrid):
- `local`: Host filesystem storage
- `rbd`: Ceph RBD via `github.com/ceph/go-ceph`
- `s3`: AWS S3/MinIO via `github.com/aws/aws-sdk-go-v2`

## Database Schema

78 tables, `applied_migrations` among them, the same on PostgreSQL and SQLite (`TestSchemaParity` proves it). Key tables:

- **users**: User credentials (bcrypt hashed passwords)
- **projects**: Projects/tenants
- **roles**, **role_assignments**: RBAC
- **instances**: VM instances (linked to flavors, images)
- **flavors**: VM flavor definitions
- **networks**, **subnets**, **ports**: Network topology
- **volumes**: Block storage volumes
- **images**: Image metadata (data in storage backend)
- **keypairs**: SSH public keys
- **compute_nodes**: Multi-node registry for VXLAN coordination
- **deleted_instances**: What a deleted server leaves for the usage reports (`os-simple-tenant-usage`): project, name, flavor figures, launch and termination times. Written in the deleting transaction, swept with the action records after `nova.instance_action_retention`, no foreign key to `projects`

Migrations live in `migrations/`, one folder for both backends. Each backend reads it through a view in which `.postgres`/`.sqlite` files are that backend's own and replace the plain file of their number. Both backends start at a generated baseline, `001` (SPEC-032 squashed the 85 earlier migrations into it; they survive only as the generators' input in `internal/database/testdata/pre-squash/`). After it comes one release migration per release, `NNN_v<semver>`. A schema change is a **fragment** in `migrations/next/` (`make migration-fragment`), never a hand-numbered file. The view assembles the fragments into the open release migration, and `make migrations-freeze` freezes them when a release is cut. Numbered files are immutable once on `main`, and CI enforces it. Every migration records its checksum in `applied_migrations`. A database that applied an earlier state of its version, or that predates the squash, is refused with the way out: recreate it. The server applies migrations at startup; `lightstack-migrate` and `make migrate` apply them by hand. Rules and conventions: `migrations/README.md`.

## Testing Guidelines

### Unit Tests
- Located alongside source files as `*_test.go`
- Test database operations with mock connections or test DB
- Test mode detection logic (stub vs real)

### Integration Tests
All integration tests are bash scripts in `test/` directory that:
1. Start Lightstack in background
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
- Database-backed unit tests run on the backend `LIGHTSTACK_TEST_DB_URL` selects: `postgres://lightstack:secret@localhost:5432/lightstack?sslmode=disable` (`make db-up`) or `sqlite:///tmp/ls-test/t.db` (each package gets a fresh file of its own beside it). CI runs both

### Test-First Development (Constitution Article III)
When implementing new features:
1. **Write tests first** - Create `*_test.go` files
2. **Get approval** - Review test strategy
3. **Confirm RED** - Tests must fail initially
4. **Implement** - Write code to make tests pass (GREEN)
5. **Refactor** - Clean up while keeping tests green

This is **NON-NEGOTIABLE** per the project constitution.

## Configuration

Configuration loaded from `config/lightstack.yaml` (or via `--config` flag).

**Critical settings:**
- `database.url`: `postgres://…` (PostgreSQL) or `sqlite:///absolute/path/lightstack.db` (single-node SQLite)
- `keystone.jwt_secret`: MUST change in production (security critical)
- `nova.libvirt_mode`: `stub` (dev) or `real` (prod)
- `neutron.networking_mode`: `stub`, `iptables`, or `ebpf`
- `cinder.storage_mode`: `stub`, `local`, `rbd`, `s3`, or hybrid (comma-separated)
- `glance.storage_mode`: `stub`, `local`, `rbd`, `s3`, or hybrid (comma-separated)
- `rate_limiting.enabled`: Enable rate limiting (default: false)
- `rate_limiting.auth_rate`: Requests/minute per IP for auth endpoints
- `rate_limiting.api_rate`: Requests/minute per project for API endpoints

**Multi-node VXLAN** (advanced):
- Set `neutron.vxlan_enabled: true`
- Configure `compute.node_id` and `compute.tunnel_ip`
- Enables cross-node VM networking via VXLAN overlay

### Default Credentials
Seed data creates:
- **User**: `admin`
- **Password**: `secret`
- **Project**: `default`

*Change these in production environments.*

## Common Patterns and Idioms

### Commit Messages
Follow conventional commits format:
```
<type>(<scope>): <description>

[optional body]
```

**Types**: `feat`, `fix`, `refactor`, `docs`, `test`, `chore`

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
- Never commit production JWT secrets
- Database passwords should use environment variables in production
- Token TTL default is 24h (configurable)

### Backwards Compatibility
- All API endpoints must maintain OpenStack API compatibility
- Breaking API changes require OpenStack microversion bumps
- Horizon dashboard compatibility is tested in `test/horizon_compat_test.sh`

### Performance
- Database connection pool default: 20 connections
- libvirt timeouts: 1 second for fail-fast
- Ceph timeouts: 1 second for fail-fast

### Platform Support
- **macOS**: Stub mode only (no libvirt/KVM)
- **Linux**: All modes supported
- **Windows**: Not tested, likely stub mode only

## Troubleshooting Development Issues

**"Failed to connect to libvirt"**: Use stub mode on macOS or ensure libvirt is running on Linux
**"Network namespace not found"**: Requires root/sudo on Linux, use stub mode otherwise
**"Database connection failed"**: Check PostgreSQL is running and connection string is correct; for SQLite, that the path is absolute and its directory writable
**"Token validation failed"**: Ensure `jwt_secret` matches between Keystone and other services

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
- 035-tenant-usage-paging: `os-simple-tenant-usage` show and index brought to upstream — paging from 2.40 (`(project_id, id)` keyset, `limit` ≤ 1000, marker in every project, `…_links` on a full page), the `start`/`end` window with deleted instances in it, hour-weighted totals, flavor name, `launched_at`, VM `state`/`terminated`, `{}` for an empty show, `detailed`, unknown parameters refused from 2.75. New table `deleted_instances` (fragment pair, no FK to projects), written in `deleteServerRecords`' transaction, swept with the action records by `instance_action_retention`. Deleting a project now leaves the services' resources, as upstream: 16 foreign keys to `projects` dropped (`role_assignments`/`credentials` keep their cascade); a `.sqlite` migration fragment may start with `-- lightstack:foreign-keys-off`, which becomes the assembled migration's header; tests clean projects up with `dbtest.DeleteProject(t, …)`. A deleted project's resources are listed (`all_tenants`/`all_projects`) and deleted by id by administrators (`common.OwnerOrAdmin`), its compute quotas through `DELETE /os-quota-sets/{id}`, its usage read by id (`common.TargetProjectAllowGone`); a token whose project is deleted or disabled answers `401`. **No new module**, no new setting.
- 036-api-version-switch: `api_version: actual | previous` (default `actual`; `LIGHTSTACK_API_VERSION` overrides; anything else refused at load) selects an entry of the per-release version table `internal/apiversion` (entries named `actual` = 2026.2 Hibiscus and `previous` = 2026.1 Gazpacho; a newer release swaps the two names and writes the new release into `actual`). Every version document, Compute's `OpenStack-API-Version` headers and its `406` read the selected entry, which each service constructor receives after the database; no handler holds a version value. Values shared by both releases are written once; both entries start at today's values (Block Storage's root `3.70` → `3.71`). Nova's `microversion` type moves to `apiversion.Microversion`. Chart value `apiVersion`. **No new module**, no schema change, no migration.
- 037-identity-release-api: Identity per release — `v3.14` for both values. Tokens carry `audit_ids` (`[own]`, or `[own, root]` from the `token` method) and an exact issue instant `iat_us`; every token body renders `audit_ids`, the s3/ec2 bodies included; a token without them is refused. `token_revocations` is replaced by `token_revocation_events` (fragment pair): token, chain and user events, each with `issued_before_us`, one validation query, kept `revoked_at + token_ttl + 1800 s`, as upstream's `revocation_event`; a token event matches by audit id alone (clock skew), chain and user events by `issued_before_us`. `apiversion.Identity` embeds the shared version and adds `CascadeRevocation`/`UserTokens` (`actual` only): cascade on `DELETE /v3/auth/tokens` (`?cascade=false` opts out) and `DELETE /v3/users/{id}/tokens` (self-or-admin, 403 before 404). Credential PATCH takes `blob` only, both values, checked before authorization in upstream's order with the first line of its jsonschema message, a mistyped value quoted as sent in JSON (`openstack credential set` is refused, as upstream). **No new module**, no new setting.
- 038-image-release-api: Image per release — `GET /` lists upstream's versions for cache on and multiple stores on (`previous`: 18 entries, `v2.17` CURRENT tenth; `actual`: 19, `v2.18` CURRENT first), `GET /v2` names `apiversion.Image.Current()`. `apiversion.Image` holds `Versions` (the shared runs written once) and three `actual`-only flags: `CacheMaintenance` (`POST /v2/cache/clean`, `/prune`, `GET /v2/cache/nodes/{id}` → `409`), `StorePreference` (`?prefer=` on download; `ImageStore.Stores()`, `DownloadImageFrom`), `DisconnectIsClientError`. Seven Lightstack-only paths moved to upstream's (`/v2/cache…` with epoch-second times, `/v2/info/import`, `/v2/info/stores[/detail]`), `POST …/stage` refused `405`. `web-download` fetches for real, both values, inside the request: upstream's import filter (http/https, 80/443, standard-notation IPs, no loopback/link-local, plus no unspecified `0.0.0.0`/`::` — register entry 7 under v2.1.0's security ground — every redirect checked, every connection pinned, no proxy), 10 GiB cap with or without `Content-Length`, `queued → importing → active`, no transfer decoding, `202` only after the fetch with the write deadline lifted for that request, the fetch detached from the request's cancellation (constitution register entry 6, v2.1.0); `POST …/import` checked in upstream's order (body `400`s before the lookup, then `409`s; `glance-direct` only on a staged `uploading` image, compare-and-set); `import_from` in `POST /v2/tasks` checked the same. Interrupted data writes: `images.reserved_by`/`reserved_owner` (fragment pair) record the node and process holding an image in `saving`/`importing`; Block Storage's reservation-owner registry moves to `internal/reservation` (one `Owner` per process, `RunSweeps`), and Glance's sweep sets a stopped process's image `killed` (upstream's failed-upload status, terminal; deleting it reclaims the data; register entry 8); one pass is `Owner.Sweep`. **No new module**, no new setting.

## Recent Changes
- 038-image-release-api: plan — `apiversion.Image` struct (list + three flags, `Current()`); the old paths' answers fall out of gin's router once the routes move (`Allow` from the method trees; an explicit 405 helper only for `actual`'s three static cache paths); the cache stays the `cached_at` record (hits 0, empty queue, prune to upstream's 10 GiB default, clean/prune/clear under one advisory lock); one download loop for default and preferred store order, which stops after a partial write; disconnect = a recorded body read error; `web-download` shares the upload's claim, finalise and undo with an `importing` status; after analysis: one reservation owner per process shared by Cinder and Glance, and a Glance sweep setting a stopped process's `saving`/`importing` image `killed` (Article II limit 4 as written; terminal, so a lapsed writer cannot race a new claim), `DisableCompression`, the write deadline lifted on the import request, register entry 6 for the synchronous `202` (SPEC-038 plan)
- 037-identity-release-api: plan — the audit chain in the claims (`audit_ids`, `iat_us`; `jwt.TimePrecision` rejected as process-wide state), one revocation-event table replacing the token-hash one (upstream's match: `issued_before >= issued_at`, root = own id for a root token; a token event ignores the instant so node clock skew cannot leave a revoked token valid), per-release flags on `apiversion.Identity`, user-token route registered only under `actual`, credential PATCH body checked before authorization with keystone's schema messages; the 13 hand-built test tokens gain audit ids through their 3 signers, `mintTestToken` among them (SPEC-037 plan)
- 036-api-version-switch: plan — leaf package `internal/apiversion` (table in Go, `Select`, `Names`); the entry is the second constructor parameter of all six services (7 production, 76 test call sites); Compute's middleware becomes a service method that resolves the microversion once and stores it on the context (no value → zero, every gate closed); characterisation tests pin today's documents for both names, synthetic-entry tests prove nothing is hard-coded; CI matrix on three jobs via `LIGHTSTACK_API_VERSION`; constitution 2.0.0 (MAJOR, approved 2026-12-15) (SPEC-036 plan)
- 035-tenant-usage-paging: plan — rewrite of `internal/nova/tenant_usage.go` around one `UNION ALL` query (live instances + `deleted_instances`) filtered by the window, keyset-paged and `LIMIT`ed; checks in upstream's order (the query schema — 2.75 keys, `limit`'s format — before the policy, then window → limit → marker). PostgreSQL stores `timestamp` as host wall clock, SQLite as UTC — consistent per backend for bound comparisons, so the window is filtered in SQL; UTC hosts assumed. `TestTenantUsageTotals` and one `TestTenantUsageConfidentiality` subtest pin today's wrong figures and change in RED (SPEC-035 plan)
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

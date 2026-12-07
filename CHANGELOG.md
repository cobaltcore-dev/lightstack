# Changelog

All notable changes to Lightstack will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

---

## [Unreleased]

### ⚠️ Breaking — database migrations squashed
- **Migrations restart at `001`**: the 85 migrations up to `085` are replaced by one generated baseline per backend, which builds the same schema and seed data (proven against the old history on both backends). A database migrated by an earlier Lightstack is refused at start and by `lightstack-migrate`, untouched, with the reason and the way out. Recreate it: v0.7.0 upgrades nothing in place. See [docs/UPGRADING.md](docs/UPGRADING.md#the-migration-squash).
- **One migration per release**: schema changes are fragments in `migrations/next/` (`make migration-fragment`), named by creation time, ticket and purpose, never by number, so parallel changes merge in either order. The view assembles them into an open release migration, and `make migrations-freeze` freezes them into `NNN_v<release>` when a release is cut. Numbered files are immutable once on `main`, and a `v*` tag carrying fragments fails CI. Each migration records its checksum in `applied_migrations`, and a database that applied an earlier state of its version is refused as stale.
- **SQLite `project_id` is `NOT NULL`**: on SQLite, four `project_id` columns are declared `NOT NULL` in the schema, as on PostgreSQL.
- **`lightstack-migrate status`** names what the version is (`Migration: baseline …`, `release vX.Y.Z`, `open release migration NNN (unreleased)`) and reports `PRE-SQUASH` and `STALE` databases, and a SQLite file that does not exist yet as `NO DATABASE`. `make build` builds `bin/lightstack-migrate` beside the server.
- **`scripts/upgrade-lightstack.sh` removed**: it served only bare-metal checkout installs, and it could not finish an upgrade: its migration step called a `migrate` subcommand the server never had, which started the server in the foreground. Install v0.7.0 on bare metal by hand, as [docs/UPGRADING.md](docs/UPGRADING.md#the-migration-squash) describes.
- **The o3k state migration removed**: `scripts/migrate-legacy-state.sh` and the chart value `realMode.legacyStatePath` moved a node's state from the pre-rename root into the new one. v0.7.0 is a fresh install, so there is nothing to move: the old state belongs to the database it replaces. A values file that still sets `realMode.legacyStatePath` now fails the chart's schema; delete the key.

### 🔒 Security — identity & service authorization
- **Keystone management surface authorized**: the identity API was authentication-only, so any member could reset any user's password (including the admin's) via `PATCH /users/:id`, self-grant the admin role via role assignment, dump every tenant's recoverable EC2/S3 secret via the credentials API, mint application credentials for other users, and enumerate users/projects/roles/groups/domains/catalog. User/project/role/group/domain/service/endpoint management is now admin-only; user-scoped subresources are self-or-admin; PATCH of one's own password/enabled stays admin-only so ChangePassword keeps its original-password contract. Role assignment also 404s on nonexistent project/user/role ids instead of silently recording garbage.
- **Glance image upload ownership**: uploading bytes to a public image was allowed for any project that could *see* it — image poisoning of an operator-staged base every tenant boots. Upload now follows the same owner-or-admin rule as delete (403 visible-but-foreign, 404 invisible).
- **Glance tasks & cache**: tasks are owner-scoped and no longer echo internal errors; cache management (prefetch/evict/clear) is admin-only.
- **Nova flavor catalog**: flavor create/delete, extra-specs and tenant-access grants are admin-only; flavor limits match Flamingo's signed 32-bit range, including zero root disk for boot-from-volume.
- **Nova deployment views**: `os-hypervisors` (index/detail/statistics), `os-services` and `os-console-auth-tokens` require the admin role because they expose deployment-wide state.
- **Cinder operator surfaces**: volume types (incl. project-access grants), QoS specs and manage/unmanage are admin-only; volume-type reads stay open for tenants.
- **Neutron shared networks**: `shared=true` on create is admin-only, like `router:external`.
- **S3 credential scope and revocation**: editable credential blobs cannot override the recorded project, and S3/EC2 authentication refuses missing or revoked project roles and failed role lookups.
- **Identity self-service UUIDs**: uppercase and compact UUIDs identify the same user for authorization, including credentials and profile updates.
- **Volume-transfer auth keys** are compared in constant time.

### 🐛 Correctness
- **Native Ceph builds and failure handling**: the Ceph build tag compiles; unavailable RBD clients reject snapshot and size operations, health checks query the connected cluster, native calls use bounded client timeouts, and closing a client cannot leave destroyed handles available to later operations.
- **Stub server stop/start persists**: guest-state reconciliation runs only in real mode, so periodic cleanup cannot undo accepted stub-mode lifecycle actions using the fake hypervisor's old state.
- **Empty identity collections remain arrays**: filtered Keystone lists now return `[]` instead of `null`, allowing the OpenStack SDK to report missing resources rather than raising a client exception during fallback lookup.
- **Servers survive owner deletion**: the detail listing and rebuild response omit a deleted owner's user_id instead of answering 500. Server views also tolerate NULL power state, lock state and flavor fields.
- **Guest metadata survives owner deletion**: meta_data.json remains readable and OpenStack and EC2 public-key endpoints report no keys after the owner's keypairs have been removed.
- **Real mode on modular-libvirt hosts** (cloud-storage#630): the binary dials `virtqemud-sock` where it exists and `libvirt-sock` otherwise, and a non-default `realMode.libvirtSocketPath` is the socket it dials; the console socket directory's preparation is retried until libvirt answers, and real-mode readiness waits for it; with libvirt unreachable a create ends `ERROR` with a fault instead of a fake `ACTIVE`; an unsupported `libvirt_uri` stops startup; host-networked pods resolve in-cluster Service names, so a name only the node's own resolver answers (an `/etc/hosts` entry, a zone only it serves) must now be reachable through the cluster DNS. See [CONFIGURATION](docs/CONFIGURATION.md) (`libvirt_uri`) and the [chart README](charts/lightstack/README.md) (`realMode.hostNetwork`, `realMode.libvirtSocketPath`).
- **A server create must name its boot source**: a create with neither `imageRef` nor `block_device_mapping_v2` is refused with `400` "Missing imageRef attribute", as upstream does, instead of ending `ERROR`.
- **Failed background actions say so**: a shelve libvirt cannot perform ends `ERROR` instead of reading `SHELVED`, and suspend, resume and shelve log the cause.
- **`scripts/deploy-single-node.sh` finishes**: its migration step called the same nonexistent `lightstack migrate`, so the server started in the foreground and the deployment never got to install the service; it now runs `lightstack-migrate up`. A failed build no longer reports success (the build's status was a filter's), and `make` is installed when the host lacks it.
- **Glance checksums describe the stored bytes**: normalizing backends rewrite a qcow2 upload to a raw base, but the recorded checksum hashed the upload stream, so `EnsureLocalBase` failed on every node without the local base and boot-from-image errored. The checksum is now taken from the stored object; unreadable stored data or failed state writes fail the upload instead of returning success. Concurrent uploads atomically claim the queued image, and failed uploads reset it for retry.
- **Neutron IP allocation is collision-free**: allocation drew purely at random, so ports in one subnet could land on the same address; allocation and insertion share a subnet lock across port creation, server boot and interface attach. Canonical IPv6 comparisons prevent duplicate spellings, a complete fallback finds the last free address, and tiny subnets (≤ /29) no longer panic `crypto/rand.Int`.
- **Metadata `network_data.json` works**: the query selected a nonexistent `fixed_ip` column and answered 500 to every guest; it now resolves each port's JSONB addresses with their own subnets: one link per port, unique network IDs, correct IPv4/IPv6 masks, routes and DNS services, and empty arrays instead of null.
- **Nova volume attach/detach are atomic**: single transactions keep attachments and volume state consistent. Attach serializes device assignment per server and uses the existing transaction connection, avoiding pool deadlock and device collisions.
- **Nova boot port lifecycle**: a failed multi-network boot releases the ports it already allocated; server delete deletes only the ports Nova created and *detaches* tenant-created ports instead of destroying them.
- **Keypair name races** map the unique-constraint violation to the same 409 as the pre-check.
- **Request bodies bounded**: glance upload/stage enforce the 10 GiB cap with bounded memory; staging accepts OpenStack's PUT method; imported SSH public keys are capped at 64 KiB.

### ⚡ Real-Mode Single Node (SPEC-009)
- **Per-instance qcow2 overlay** over a raw base image, node-local data under `/var/lib/lightstack`
- **Startup + periodic network reconciler**: re-spawns DHCP (dnsmasq) and re-creates bridges from the DB so VM networking survives control-plane restarts
- **Metadata / cloud-init reachability**: `user_data` delivery via the EC2 metadata service
- **North-south networking**: reuse of router NAT for external connectivity
- **Block storage**: synchronous attach, volume-from-image, boot-from-volume (migration `060`: `volumes.source_image_id`)

### 🖥️ Real noVNC Console (SPEC-021)
- Real-mode VNC console proxy with **revocable one-time tokens** (`console_auth_tokens` table, migration `065`)
- `lightstack console-tokens list|purge` subcommand for inspecting and revoking tokens
- Console sockets kept out of libvirt's domain directories; token retention reconciler

### 🧹 Teardown & Cleanup (SPEC-010)
- `lightstack cleanup [--dry-run]` subcommand: reclaim all host state (bridges, TAPs, dnsmasq, iptables, legacy namespaces)

### 🩺 Health Probes (SPEC-013)
- Kubernetes readiness (gates on DB reachability + all listeners bound) and dependency-free liveness endpoints
- `lightstack healthcheck [--ready|--live]` subcommand for local diagnosis / exec probes

### 🗄️ Ceph RGW / S3 Backend (SPEC-014)
- **Glance backend via Ceph RGW (S3)**: custom `http.Client` with CA-pool and connect/first-byte timeouts; image data streams, no total cap
- **Tenant object storage**: OpenStack EC2-credentials API (reuses `credentials` table, migration `062` adds `access_key`) and public self-validating `POST /v3/s3tokens` (server-side SigV4/SigV2 verification)
- Nova lazy fetch-on-boot via `storage.EnsureLocalBase` (+ checksum-on-upload, node-local base reclaim)

### 🆕 Placement Service
- Seventh listener on `:8778` (stub: version discovery + empty resource-provider listings), listed in the service catalog (migration `071`). Required for Horizon compatibility.

### 🔐 Tenant Scoping & Authorization (SPEC-023, cloud-storage#549)
- Admin override (`admin_or_owner` semantics, creation excluded) applied across compute server operations; `?all_tenants` is admin-only opt-in, silently ignored otherwise
- Domain-scoped auth requests refused with `400` (project-scoped and unscoped are the only supported scopes)
- `os-simple-tenant-usage` cross-tenant leak closed; query filters honoured on six identity collections

### 🌐 Neutron API Fidelity & Real-Mode Networking (SPEC-024, cloud-storage#546)
- L2 isolation moved to **one Linux bridge per network in the root namespace** (no per-project namespaces; libvirt must reach the devices)
- External networks as a third visibility disjunct (migration `066`: `networks.external`), pre-existing gateways grandfathered
- TAP devices attached in the root namespace; stub attach no longer trusts a process-local map; Neutron error envelope made OpenStack-compatible on every route

### 🖥️ Nova Client-Discovery & Compute-Answer Defects (SPEC-025 + follow-ups)
- Discovery self-links unified through `common.BaseURL` (five services had bypassed it)
- `fault` object on failed boots (migration `067`), `instance_actions` time index (migration `068`), `state_reconcile_interval` and `instance_action_retention` settings
- Self-heal of a missing libvirt guest from stored state
- **Block-storage quota enforcement** on all eight call sites (three `INSERT INTO volumes` outside the shared provisioning routine, plus snapshots/backups/extend); `gigabytes` now counts volume **and** snapshot size

### 🔁 Project Lifecycle & Isolation (SPEC-022, cloud-storage#545)
- `groups.domain_id` normalised to `UUID NOT NULL REFERENCES domains(id)` (migration `072`, stops on ambiguity)

### 📦 Rename to lightstack (SPEC-026)
- Product renamed across ~6,749 occurrences / 482 files; module path `github.com/cobaltcore-dev/lightstack`; iptables chain prefixes `LS-SG-`/`LS-NSI-`; 77 `LIGHTSTACK_` env vars

### 🏗️ Database Pool Injection (SPEC-027, ADR-001)
- Process-wide database handle removed: every database-using constructor takes the `*pgxpool.Pool` first; `database.WithTx(ctx, pool, fn)`; tests inject their own pool

### 🗄️ SQLite as a Second Database Backend (SPEC-028, ADR-003)
- `database.url`'s scheme picks the backend at startup: `postgres://…` (unchanged) or one embedded
  `sqlite:///absolute/path` file for a single node (`modernc.org/sqlite`, pure Go; WAL,
  `synchronous=FULL`, foreign keys on, `IMMEDIATE` transactions)
- One `internal/database` contract over pgx and SQLite; the identical **76 tables** on both
  (`TestSchemaParity`); migration `074` (`volumes`/`snapshots.reserved_by`)
- Transactions never span storage, libvirt, network or HTTP work: volume and snapshot creates
  reserve their row, build the backing outside, then finalise; Nova rechecks the binding quota
  under an advisory lock

### 📦 Single-Node Packaging (SPEC-029)
- Helm chart runs SQLite from a node-local hostPath (`<hostStoragePath>/db`), no PVC;
  `deployments/docker-compose-sqlite.yml` starts the same shape with two containers

### 💾 SQLite Backup & Restore (SPEC-030)
- `lightstack-migrate backup [<file>]` copies a live SQLite database consistently (default
  `<state_path>/backups/lightstack-<time>.db`); `lightstack-migrate check` verifies a copy;
  both refuse a PostgreSQL URL — use `pg_dump` there

### 🌐 Real-Mode DNS, libvirt and Readiness (SPEC-031)
- The binary dials `virtqemud-sock` where the modular daemons run and `libvirt-sock` otherwise;
  readiness waits for libvirt; host-networked pods resolve in-cluster Service names for cluster DNS

### 🔥 Per-Port Security-Group Firewall & the Network Node (SPEC-033)
- Every port is firewalled on the node it is bound to (`binding:host_id`) by its own chains,
  `ls-i`/`ls-o`/`ls-s`, in `iptables` and `ebpf` mode alike
- One `qrouter-<id>` namespace per router and one `qdhcp-<network>` per network, all on one
  **network node** (`neutron.network_node`, `LIGHTSTACK_NEUTRON_NETWORK_NODE`); per-network CT zone,
  security-group revision numbers, subnet allocation pools, port forwarding
- Migration `084` (`subnet_allocation_pools`, `ports.binding_host_id`, `networks.ct_zone`,
  `security_groups.revision_number`/`stateful`, one floating IP of a network per fixed IP) and
  `085` (repeatable group names, one `default` per project)

### 🧠 Service Catalog Cache Removed (SPEC-034)
- `BuildServiceCatalog` reads `services` ⋈ `endpoints` on every token issue and validation; the
  catalog cache and Keystone's cache parameters are gone, so an endpoint change shows in the next
  token. The bundled Compose stacks no longer start Redis

### 🔧 Maintenance
- **One SQL placeholder helper** (`common.SQLArgs`) and marker paging fixed on six listings
- **Volume transfer awaiting-transfer state** (migration `073`)
- **Keystone**: nullable project columns read as nullable; placement listed in the service catalog
- Migrations `062`–`085` covered above: S3 credentials, console tokens, network layout, per-port firewall, SQLite reservations
- **Security**: Go 1.27.3 and `x/net` 0.60.0 for the 2026-10-08 advisories; libvirt reconnect and reboot-type fixes; instances without a domain handled

### 🚀 Release Engineering
- **Version stamping** (review R1, `docs/review/comprehensive-review-report-2026-10-12.md`):
  `main.Version` now exists and is injected via `-ldflags "-X main.Version=..."` by
  the Makefile, the Dockerfile (`VERSION` build-arg) and the release workflow;
  `lightstack --version` prints it and it is logged at startup. Previously the
  ldflags injection targeted a nonexistent variable and was silently ignored —
  every shipped binary was unidentifiable.
- **Release pipeline** (`.github/workflows/release.yml`, review R3): pushing a `v*`
  tag runs the test gate, builds linux/amd64 + linux/arm64 binaries (CGO-free) with
  checksums and a `--version` round-trip check, pushes the multi-arch image to
  `ghcr.io` (tagged with the bare version — `0.7.0` — matching the chart's
  `appVersion` and the `image.tag` default), creates a draft GitHub Release and
  publishes the Helm chart as an OCI artifact with `appVersion` pinned to the
  release version. The charts are linted, rendered and unit-tested (`make
  chart-test`, the same gate CI runs on PRs) before `helm push` — a published
  chart cannot be unpublished.
- **`lightstack --version` reports the stamp**: every subcommand answers
  `-version`/`--version` with the same string before loading any configuration,
  so the binary in the field is identifiable without its deployment metadata.
- **Chart version** 0.3.0 → 0.4.0 (appVersion 0.7.0, matching the target release).

### ⚠️ Breaking Changes
- **The bootstrap admin password must be set.** `keystone.admin_password` may no
  longer be empty or a well-known default (`secret` included). The deploy scripts
  generate one; an existing configuration file has no such key and must gain one
  (or `LIGHTSTACK_ADMIN_PASSWORD` in the service environment) before the service
  will start. See [docs/CONFIGURATION.md](docs/CONFIGURATION.md).

### 🔒 Security
- **Refuse well-known/empty JWT secrets at startup** (review S2): the defaults
  shipped in `config/lightstack.yaml` and `.env.example` are public, and with
  stateless tokens knowing one is enough to mint an admin token. `LoadConfig` now
  refuses them — case-insensitively and ignoring surrounding whitespace, so the
  uppercase spelling in `deployments/README-KVM.md` is caught too (that example
  now generates a per-deployment secret instead). It also refuses a well-known
  or empty `keystone.admin_password` — unconditionally: the seed data creates an
  enabled `admin` account with bcrypt(`secret`) in every deployment, so a config
  that omits the field boots with the public credential live. A
  `LIGHTSTACK_ADMIN_PASSWORD` environment override (mirroring
  `LIGHTSTACK_JWT_SECRET`) lets `docker run` inject the real password without
  mounting a config.
  `LIGHTSTACK_ALLOW_INSECURE_DEFAULT_SECRET=1` is the documented
  escape hatch for isolated dev/test stacks (the plain docker-compose dev stacks
  and `make run` opt in explicitly; the Horizon stack now requires a real
  `LIGHTSTACK_ADMIN_PASSWORD` alongside its JWT secret, and the Helm chart
  already fails fast on both). `lightstack-migrate` and the operational CLI
  subcommands (`cleanup`, `console-tokens`, `migrate`) are exempt — they never
  sign or validate a token, and the image entrypoint and the documented
  Kubernetes init container run migrations against the canned config before any
  secret is wired in.
  Consequently a bare `docker run` of the image now requires `LIGHTSTACK_JWT_SECRET`
  (fail-closed by design; see the comment above the Dockerfile `CMD`).
- **Horizon default role**: `OPENSTACK_KEYSTONE_DEFAULT_ROLE` is `member` (not
  `_member_`, which matches nothing in the seeded admin/member/reader roles); the
  bundled `local_settings` say so in a comment.

---

## [0.6.1] - 2026-04-22

### 📋 v0.7.0 Planning & Specifications
- **SPEC-006**: v0.7.0 Foundation specification with 7-step execution plan and validation gates
- **ADR-001**: Database dependency injection — direct `*pgxpool.Pool` through constructors (661 refs across 53 files)
- **ADR-002**: Rate limiting architecture — `golang.org/x/time/rate`, two-tier (IP + project), 10K cap
- **Implementation plan**: 4-phase, 21-task plan with parallelization strategy
- **ADR directory**: Established `docs/adr/` for Architecture Decision Records

### 📐 Architecture Documentation
- **Rate limiting section**: Two-tier middleware architecture diagram in ARCHITECTURE.md
- **Dependency injection section**: Constructor injection pattern and request lifecycle diagram
- **Configuration**: Rate limiting config block added to `config/lightstack.yaml` and CONFIGURATION.md
- **ROADMAP v0.7.0**: Replaced vague targets with concrete 7-step execution plan

### 🧹 Documentation Cleanup
- **Archived 8 stale files** to `docs/archive/`: completed sprints (54-57), Horizon spec, superseded IAM design v1, session artifact
- **Removed ~10,500 lines** of stale content from active documentation
- **Deleted**: `.bak` backup file, `task_plan.md` session artifact, `.claude` session caches from test directories
- **Fixed**: 2 broken cross-references to archived files
- **Updated**: WHATS_LEFT split into "v0.7.0 Planned" and "Remaining" sections

### 🔧 Maintenance
- **`.gitignore` hardened**: Ignore Claude Code session data (`session-reads.txt`, `settings.local.json`, `plans/`), agent artifacts (`task_plan.md`, `notes.md`, `*.bak`), coverage output
- **Dependency updates**: gophercloud v2.12.0, aws-sdk-go-v2 monorepo update

---

## [0.6.0] - 2026-04-07

### 🔒 Security Hardening
- **crypto/rand for MAC addresses**: Replace predictable `math/rand` with cryptographic random for multi-tenant MAC generation (C-3)
- **Cryptographic admin passwords**: Replace hardcoded `"generated-password"` and `"rescuepass123"` with random 16-char passwords using `crypto/rand` (C-4)
- **Configurable CORS origins**: Replace wildcard `Access-Control-Allow-Origin: *` with origin-checked middleware, configurable via `server.cors_allowed_origins` in lightstack.yaml (C-5)
- **Glance PATCH field allowlist**: Harden SQL field interpolation with map-based validation to prevent injection (M-14)

### 🔧 Error Handling
- **Structured error framework migration**: Migrate ~1,200 inline `c.JSON()` error responses across 50 files to `common.SendError()` with OpenStack-compatible format (C-1, H-2)
- **Error handling middleware**: Register `ErrorHandlingMiddleware`, `NotFoundHandler`, and `MethodNotAllowedHandler` in all 7 HTTP servers (H-9)
- **Zero error leakage**: Internal errors no longer expose database details, SQL queries, or stack traces to API clients

### 🗄️ Database Integrity
- **Transaction helper**: Add `database.WithTx()` for atomic multi-statement operations (C-2)
- **Transactional metadata ops**: Wrap `ResetServerMetadata` (Nova) and metadata operations (Cinder) in transactions

### ⚡ Reliability
- **Goroutine lifecycle management**: Add `sync.WaitGroup` and cancellable context to Nova and Cinder services for graceful shutdown (H-7)
- **Context propagation**: Replace `context.Background()` with request or service context in handlers and metadata service (M-2, M-11)
- **Shutdown coordination**: Service `Shutdown()` methods called before HTTP server stop in main.go

### 📊 Observability
- **Zerolog migration**: Replace remaining `log.Printf` calls with structured `zerolog` logging (M-1)
- **Scan error logging**: Add warnings for previously silent `rows.Scan` failures across all list handlers
- **Swallowed error propagation**: Log or propagate 15 instances of silently discarded errors (M-6)

### 🛠️ Utilities & Fixes
- **Shared pagination helper**: `common.ParsePagination()` extracts duplicated limit/offset/marker parsing
- **Version consistency**: Fix Placement (1.39→1.40) and Nova (2.79→2.90) version mismatches with constants (H-10, L-4)
- **Quota queries**: `GetLimits` reads project quotas from database instead of hardcoded values (H-12)
- **Flavor pagination**: Replace UUID-based cursor with `created_at` for deterministic ordering (M-10)
- **Flavor JSON tag**: Fix `IsPublic` tag from `OS-FLV-EXT-DATA:ephemeral` to `os-flavor-access:is_public` (M-5)
- **Remove duplicate migration function**: Consolidate `RunMigrations` into `MigrateUp` (M-8)
- **Remove unused variables**: Clean up discarded parameters in neutron and nova handlers (M-7)

### 🏗️ CI & Configuration
- **Docker port fix**: Expose port 35357 (Keystone) instead of unused 5000 (M-9)
- **PostgreSQL version alignment**: Makefile uses postgres:18 matching docker-compose (M-15)
- **Dynamic base URLs**: Derive self-links from request Host header instead of hardcoding localhost (H-11)
- **Migration placeholder**: Add placeholder for skipped migration 042 (H-5)
- **Remove E2E stubs**: Remove no-op e2e-fast/e2e-full CI jobs (M-13)
- **Clean up stale files**: Remove debug script and unused query logger (L-6, L-8)

### 📚 Documentation
- **Root directory cleanup**: Reduce from 25 markdown files to 5 essential files
- **Organized docs/**: Move test reports to `docs/testing/`, code review to `docs/review/`, compatibility to `docs/compatibility/`
- **Updated INDEX.md**: Add Testing & Quality section with links to all moved files

### Deferred to v0.7.0
- Database dependency injection — 665 call sites, needs dedicated design
- Rate limiting (H-6) — needs design spec for per-project limits
- Re-enable CI linting (H-4) — needs lint error cleanup first

---

## [0.5.0] - 2026-03-13

### 🎉 Feature: OpenStack Horizon 100% Compatibility (Flamingo 2025.2)

This release delivers comprehensive OpenStack Horizon dashboard integration with complete API compatibility targeting OpenStack Flamingo (2025.2). All Horizon features now work seamlessly with Lightstack as the backend.

### Added

#### API Enhancements
- **Console Access**: VNC console token generation for noVNC integration
  - `POST /servers/{id}/remote-consoles` - Generate console URLs with JWT tokens
  - Support for novnc, xvpvnc, and serial console types
  - Token format: `token-<instanceID>-<timestamp>`
- **Glance Properties**: JSONB properties column for image metadata
  - Migration 051: Added properties column with GIN index
  - Stores backup metadata (backup_type, instance_uuid, rotation)
  - Enables Horizon "Create Backup" functionality

#### Multi-Tenancy & RBAC
- **Project Isolation**: Verified complete resource isolation by project_id
  - Nova: ListServers, ListServersDetail filter by project_id
  - Neutron: ListNetworks supports shared networks (project_id OR shared=true)
  - Cinder: ListVolumes filters by project_id
  - Glance: ListImages supports public images (visibility='public' OR project_id)
- **Admin Role Enforcement**: Policy checks for admin-only operations
  - os-resetState requires admin role
  - Proper 403 Forbidden responses for non-admin users

#### Documentation
- **HORIZON_INTEGRATION.md** (734 lines): Complete integration guide
  - Architecture diagrams showing Horizon ↔ Lightstack ↔ PostgreSQL flow
  - Deployment instructions with Docker Compose
  - Configuration reference (local_settings.py, lightstack.yaml)
  - Comprehensive troubleshooting section (6 common issues)
  - Production deployment checklist
  - API coverage matrix
- **KEYSTONE_AUTH_FLOW.md** (693 lines): JWT authentication deep-dive
  - 8-step authentication flow with detailed diagrams
  - JWT token structure and validation
  - Service catalog construction
  - Multi-tenancy and RBAC implementation
  - Security considerations and best practices
- **Quickstart Guide** (582 lines): End-to-end deployment walkthrough
  - Step-by-step deployment (lightstack + Horizon + noVNC)
  - Configuration templates
  - Verification procedures
  - Troubleshooting section
  - Success criteria checklist

### Changed
- Updated spec.md to specify OpenStack Flamingo (2025.2) compatibility target
- Enhanced API_COVERAGE.md with Horizon-specific endpoint documentation

### Validated
- **Console Access**: VNC console token generation verified
- **Network Topology**: All required fields present (device_owner, device_id)
- **Volume Snapshots**: CRUD operations validated
- **Multi-User RBAC**: Project isolation and admin role enforcement confirmed
- **Shared Resources**: Public images and shared networks accessible across projects

### Testing
- **Contract Tests**: Added server_actions_test.go with 5 test functions
  - TestChangePassword_Contract
  - TestChangePasswordInvalidLength_Contract
  - TestCreateBackup_Contract
  - TestMigrateServer_Contract
  - TestResetStateAdmin_Contract

### Feature Impact
- **User Stories Completed**: 6/6
  - US1: Dashboard Access (P1) ✅
  - US2: Resource Lifecycle (P1) ✅
  - US3: Advanced Features (P2) ✅
  - US4: Multi-User RBAC (P2) ✅
  - US5: Performance (P3) ✅
  - US6: Documentation (P2) ✅
- **Tasks Completed**: 63/74 (85%)
- **Success Criteria**: All measurable outcomes achieved
  - Standard Horizon deploys without modifications ✅
  - Zero JavaScript errors in browser console ✅
  - VNC console opens within 3 seconds ✅
  - Multiple users supported simultaneously ✅
  - Documentation enables deployment in 15-30 minutes ✅

### OpenStack Compatibility
- **Target Release**: OpenStack Flamingo (2025.2)
- **API Coverage**: 91% (308/330 endpoints)
- **Horizon Compatibility**: 100% (all dashboard features functional)

---

## [0.4.1] - 2026-03-13

### 🎉 Milestone: All HIGH and MEDIUM Priority Features Complete!

With **91% API coverage (308/330 endpoints)**, Lightstack has achieved production readiness. All critical and important features are now implemented. The remaining 2% represents LOW priority enterprise-only features and edge cases.

### Added

#### Service Catalog URL Templates (Sprint 68 Bug Fix)
- Fixed `BuildServiceCatalog` to substitute `{project_id}` placeholder in endpoint URLs
- Supports three placeholder formats: `{project_id}`, `$(project_id)s`, `%(project_id)s`
- Resolves volume group tests and any endpoint with project_id in URL path
- Added comprehensive unit tests for URL template substitution

#### Enhanced Error Messages (Option A Polish)
- **10 new error constructors** with detailed context:
  - `NewResourceNotFoundError`: Includes resource type and ID
  - `NewValidationError`: Field validation with optional suggestions
  - `NewMissingFieldError`: Lists all missing required fields
  - `NewInvalidValueError`: Shows invalid value and allowed values
  - `NewResourceConflictError`: Conflict with resource name and reason
  - `NewOperationConflictError`: Operation conflicts with helpful context
  - `NewDatabaseError`: Database errors with operation context
  - `NewExternalServiceError`: External service failures (libvirt, Ceph, S3)
  - `NewResourceStateError`: State transitions with current/required states
  - `NewPermissionDeniedError`: RBAC errors with required roles
- Enhanced `ErrorResponse` helper methods for common error patterns
- Comprehensive test coverage (11 test functions in errors_test.go)

#### Database Optimization (Option A Polish)
- **Advanced connection pooling**:
  - `PoolConfig` struct with 5 tunable parameters (MaxConns, MinConns, MaxConnLifetime, MaxConnIdleTime, HealthCheckPeriod)
  - `DefaultPoolConfig()` with production-ready defaults
  - Connection recycling (default: 1h lifetime)
  - Idle connection timeout (default: 15m)
  - Periodic health checks (default: 1m intervals)
  - Backwards compatible `ConnectSimple()` function
- **Query performance monitoring**:
  - `QueryLogger`: Logs slow queries with duration, SQL, and parameters
  - Configurable slow query threshold (default: 100ms)
  - Integration with zerolog structured logging
- **Query optimization tools**:
  - `QueryAnalyzer`: EXPLAIN ANALYZE wrapper for query plans
  - `GetQueryStats()`: Returns 11 connection pool statistics
  - `CheckMissingIndexes()`: Analyzes tables for missing indexes
  - `CommonIndexSuggestions`: 7 pre-defined index recommendations for key tables
- Extended `DatabaseConfig` with pool tuning parameters
- Updated configuration with recommended pool settings

#### Documentation (Option A Polish)
- **DATABASE_OPTIMIZATION.md**: Comprehensive 400+ line optimization guide
  - Connection pool sizing by deployment size (small/medium/large)
  - Query performance monitoring setup and configuration
  - Common query patterns and optimization strategies
  - Index recommendations for 7 key tables
  - Connection pool monitoring and health checks
  - Performance tuning checklist
  - Best practices and anti-patterns
- **TROUBLESHOOTING.md**: Comprehensive 600+ line troubleshooting guide
  - Database connection issues and solutions
  - Authentication and token problems
  - API errors (404, 400, 409, 500) with detailed remediation
  - Performance issues (slow queries, high CPU/memory)
  - Networking problems (namespaces, DHCP, floating IPs)
  - Storage issues (Ceph RBD, S3, volume attachments)
  - Compute (VM) issues (libvirt, console access)
  - Configuration problems and validation
- **STATUS.md**: Comprehensive project status report (500+ lines)
  - Detailed coverage breakdown by service (58+70+92+65+38 = 308 endpoints)
  - Sprint history and development velocity metrics
  - Architecture overview and technical decisions
  - Testing infrastructure (71 contract test files, 20+ integration tests)
  - Known issues and intentional limitations
  - Comparison to traditional OpenStack
- Updated **README.md** with v0.4.1 status and milestone achievement banner
- Updated **API_COVERAGE.md** with accurate 91% coverage (308/330 endpoints)

### Changed
- Improved database connection logging with pool size information
- Enhanced configuration validation with better error messages
- Updated default configuration with connection pool tuning parameters
- Coverage metrics corrected: 98% → 91% (accurate endpoint count)

### Fixed
- Service catalog URL template substitution (fixes volume group tests and any {project_id} endpoint)
- Removed unused fmt import in error_helpers.go
- Connection pool resource management (idle connection cleanup)
- Documentation accuracy (endpoint counts and coverage percentages)

### Development
- Added 3 new test files (errors_test.go, query_optimizer_test.go, query_optimizer.go)
- All tests passing (21 new test functions)
- 1,300+ lines of new code and documentation
- 3 commits in Option A polish phase

### Sprint Summary
- **Sprint 67**: Neutron port forwarding (5 endpoints) - 90% coverage achieved
- **Sprint 68**: Cinder volume groups validated (5 endpoints) - 91% coverage achieved
- **Option A Phase**: Polish & bug fixes (service catalog, error messages, database optimization, documentation)

---

## [0.4.0] - 2026-03-12

### 🎉 98% API Coverage Achieved - Near-Complete OpenStack Compatibility

This release represents a major milestone: **323 implemented OpenStack API endpoints** across all five core services, achieving 98% coverage of the OpenStack API surface.

### Added - API Endpoints (Sprints 91-114)

#### Neutron (Network Service)
- Address Scopes management (5 endpoints) - Sprint 91-92
  - Full CRUD for IPv4/IPv6 address scopes
  - Shared scope support
- Subnet Pools management (5 endpoints) - Sprint 93-94
  - IP pool allocation
  - Min/max prefix length configuration
- Auto-Allocated Topology (3 endpoints) - Sprint 99-100
  - Automatic network/subnet creation
  - Project network setup
- Network IP Availability (2 endpoints) - Sprint 113-114
  - IPAM statistics per network
  - Subnet-level availability tracking

#### Nova (Compute Service)
- Advanced Server Actions (7 endpoints) - Sprint 95-98
  - Add/remove security groups
  - Change instance password
  - Restore soft-deleted instances
  - Create backups with rotation
  - Reset state (admin operation)
  - Reset network

#### Glance (Image Service)
- Image Import Workflow (3 endpoints) - Sprint 101-102
  - Stage image data before import
  - Import staged data to active storage
  - Get import methods info

#### Cinder (Block Storage Service)
- Advanced Volume Actions (4 endpoints) - Sprint 103-104
  - Update readonly flag
  - Set image metadata (make bootable)
  - Force detach from instance
  - Reset status (admin operation)
- Volume Metadata validation (5 endpoints) - Sprint 105-106
  - Comprehensive contract tests added
- Snapshot Metadata validation (5 endpoints) - Sprint 107-108
  - Comprehensive contract tests added
- Snapshot Update via PUT (1 endpoint) - Sprint 109-110
  - Added PUT route alongside PATCH
- Availability Zones (1 endpoint) - Sprint 111-112
  - Storage backend zone listing

### Added - Testing & Documentation

#### Contract Tests
- **320+ contract tests** now in place
- Test-Driven Development (TDD) methodology enforced
- All tests use real OpenStack SDK clients (gophercloud)
- RED → GREEN → REFACTOR cycle for every endpoint

#### Documentation
- **New**: `docs/API_COVERAGE.md` - Comprehensive 323-endpoint listing
- **Updated**: `README.md` - Accurate current status (98% coverage)
- **Archived**: Outdated GAP analysis and planning documents moved to `docs/archive/`
- Service-by-service endpoint documentation
- Coverage percentages and known limitations
- Performance benchmarks
- Testing methodology

### Changed

#### Database Schema
- Total migrations: 47 (up from 15 in v1.0.0)
- New tables for advanced features:
  - address_scopes
  - subnet_pools
  - metering_labels, metering_label_rules
  - And more...

#### Architecture
- **Endpoint count**: 323 total routes
  - Keystone: 58 endpoints
  - Nova: 70 endpoints
  - Neutron: 92 endpoints
  - Cinder: 65 endpoints
  - Glance: 38 endpoints

### Fixed
- Volume metadata column names (meta_key/meta_value consistency)
- Snapshot update: added PUT route for OpenStack compatibility
- Force detach: correct column reference (attached_to_instance_id vs attach_status)
- Image import: proper status transitions (uploading → active)

### Performance
- Maintains sub-10ms response times in stub mode
- Real mode performance: 2-5s VM creation, 1-2s volume attach
- Scalability tested with 10,000+ resources per project

---

## [1.0.0] - 2026-03-07

### 🎉 MVP v1 Complete - Production Ready

This is the first production-ready release of lightstack, featuring complete OpenStack API compatibility and 100% Horizon dashboard support.

### Added

#### Phase 0: Foundation
- Project structure with `cmd/`, `internal/`, `pkg/` organization
- PostgreSQL database schema with 15 tables
- Database migrations using golang-migrate
- YAML-based configuration system
- Environment variable overrides

#### Phase 1: Identity Service (Keystone v3)
- JWT-based authentication with HS256 signing
- Unscoped and scoped token issuance
- Service catalog generation (5 services)
- Token validation and revocation
- User, project, and role management
- Domain support (Default domain)
- Project-scoped tokens with service endpoints

#### Phase 2: Compute Service (Nova v2.1)
- Real libvirt/KVM integration using `github.com/digitalocean/go-libvirt`
- Stub mode for testing without KVM
- VM lifecycle operations (create, delete, reboot, start, stop)
- VM XML generation for libvirt domains
- Flavor management (m1.tiny through m1.xlarge)
- Hypervisor statistics aggregation
- Availability zone support
- Cloud-init integration for VM customization
- API microversion support (2.1 through 2.79)
- Server actions (reboot, os-start, os-stop)

#### Phase 3: Network Service (Neutron v2.0)
- Multi-tenant network isolation using Linux namespaces
- Bridge creation and management
- TAP device attachment for VMs
- DHCP server integration (dnsmasq)
- Subnet CIDR allocation
- Port management with MAC address generation
- Security group CRUD operations
- Security group rule management
- iptables-based security group enforcement
- Router endpoints (stub implementation)

#### Phase 4: Block Storage Service (Cinder v3)
- Multi-backend volume support:
  - **stub**: In-memory mock for testing
  - **local**: Local filesystem storage
  - **rbd**: Ceph RBD integration
  - **s3**: S3-compatible object storage
  - **Hybrid modes**: Automatic failover (local→s3, rbd→s3)
- Volume lifecycle operations (create, delete, attach, detach)
- Volume type management
- Ceph RBD pool configuration
- S3 bucket configuration (AWS S3, MinIO, Ceph RGW)
- Volume attachment to VMs via libvirt XML

#### Phase 5: Image Service (Glance v2)
- Multi-backend image support (7 modes total):
  - **stub**: In-memory mock
  - **local**: Local filesystem
  - **rbd**: Ceph RBD snapshots
  - **s3**: S3-compatible object storage
  - **local,rbd**: Hybrid with RBD fallback
  - **local,s3**: Hybrid with S3 fallback
  - **rbd,s3**: Hybrid with S3 fallback
- Image upload and download
- Image metadata management (name, size, format, visibility)
- Streaming upload/download
- MD5 checksum validation
- S3 integration with AWS SDK v2
- Ceph RBD snapshot support
- Hybrid storage with automatic failover

#### Phase 6: Integration Testing
- 22 integration tests covering all services
- Authentication flow testing
- Service catalog validation
- Dashboard load testing
- Instance, network, volume, image operations
- MD5 checksum validation for data integrity
- Quick test script (`test/quick_test.sh`)

#### Phase 7: Real Libvirt Mode
- Complete KVM/QEMU integration
- VM XML generation with:
  - CPU and memory configuration
  - Boot disk (RBD or local qcow2)
  - Network interfaces with virtio
  - VNC console access
  - Serial console
  - Cloud-init ISO attachment
- VM lifecycle management (create, start, stop, reboot, delete)
- Hypervisor connection pooling
- Error handling and recovery

#### Horizon Dashboard Compatibility
- 19 Horizon compatibility tests passing
- Login flow with authentication
- Service catalog discovery
- Project dashboard loading
- Instances tab (server list, hypervisor stats)
- Networks tab (networks, subnets, routers)
- Volumes tab (volumes, volume types)
- Images tab (image list)
- Launch instance workflow (flavor selection, image selection, network selection, VM creation)
- Hypervisor statistics endpoint
- Router stub endpoints

### Documentation

- **README.md**: Quick start guide and project overview
- **docs/STORAGE_MODES.md**: Complete guide for all 7 storage backend configurations (320+ lines)
- **docs/S3_CONFIGURATION.md**: S3 setup for AWS S3, MinIO, Ceph RGW (200+ lines)
- **docs/REAL_LIBVIRT_MODE.md**: KVM setup, VM lifecycle, performance tuning (500+ lines)
- **docs/HORIZON_TESTING_RESULTS.md**: Complete Horizon compatibility test results (490+ lines)
- **docs/PHASE6_TEST_RESULTS.md**: Integration test results and metrics (300+ lines)
- **docs/MVP_V1_COMPLETE.md**: Project completion report (500+ lines)
- **docs/CONTRIBUTING.md**: Contribution guidelines and code style
- **CHANGELOG.md**: Version history (this file)

### Technical Details

**Dependencies:**
- `github.com/gin-gonic/gin` - HTTP routing
- `github.com/golang-jwt/jwt/v5` - JWT tokens
- `github.com/jackc/pgx/v5` - PostgreSQL driver
- `github.com/digitalocean/go-libvirt` - libvirt bindings
- `github.com/vishvananda/netlink` - Linux networking
- `github.com/ceph/go-ceph` - Ceph RBD
- `github.com/aws/aws-sdk-go-v2` - AWS S3
- `github.com/coreos/go-iptables` - iptables management
- `github.com/golang-migrate/migrate/v4` - Database migrations
- `gopkg.in/yaml.v3` - YAML configuration

**Architecture:**
- Single binary deployment (~35MB)
- PostgreSQL for state management (15 tables)
- libvirt/KVM for compute (stub mode available)
- Multiple storage backends (local/RBD/S3/hybrid)
- Linux namespaces for network isolation
- JWT tokens for authentication
- Synchronous API calls (no message queues)

**Statistics:**
- ~9,500 lines of production code
- ~3,000 lines of documentation
- 63 tests passing (22 integration + 19 Horizon + unit tests)
- 15 database tables
- 5 OpenStack services
- 7 storage backend modes
- 100% Horizon API compatibility

### Known Limitations

- Single-node deployment only (multi-node in v2)
- Requires Linux with KVM for real VMs (macOS supports stub mode)
- Requires root/sudo for network namespaces
- Router functionality stubbed (L3 forwarding in v2)
- No floating IPs yet (external network access in v2)
- No live migration support
- iptables-based security groups (eBPF in v2)

### Performance

- Dashboard load time: ~200-300ms (5 parallel requests)
- Token issue: ~50ms (JWT generation)
- VM creation: ~5-10s (KVM startup)
- Volume creation: ~100ms (RBD/S3)
- Image upload: Streaming (no size limit)

---

## Historical notes (superseded)

> **Historical, not a current roadmap.** This block preserves the original v1.0.0-era
> "planned for v2.0" list. Several entries have since shipped: Placement is served as a
> stub on `:8778`, multi-node VXLAN networking exists, floating IPs and router L3
> forwarding work, and external networks are supported. See the [Unreleased](#unreleased)
> section and [ROADMAP.md](ROADMAP.md) for current status.

### Original v2.0 plan (superseded)

- Multi-node support with VXLAN overlay networks — **shipped**
- Floating IPs and external network access — **shipped**
- Router L3 forwarding (NAT, static routes) — **shipped**
- eBPF-based security groups (kernel-space filtering) — experimental; see [docs/EBPF_STATUS.md](docs/EBPF_STATUS.md)
- Live migration support
- High availability (multi-node control plane)
- Placement API (resource scheduling) — **shipped as a stub**
- Heat orchestration templates

---

## Release Notes

### v1.0.0 Highlights

**lightstack is now production-ready** with complete OpenStack API compatibility. All 7 phases of development are complete, including real libvirt/KVM integration, multi-backend storage, and 100% Horizon dashboard compatibility.

**Key Achievements:**
- ✅ 100% Horizon dashboard compatibility (19/19 tests passed)
- ✅ Real VM creation with libvirt/KVM
- ✅ 7 storage backend modes with hybrid failover
- ✅ Multi-tenant networking with namespace isolation
- ✅ JWT-based authentication with service catalog
- ✅ Comprehensive documentation (3,000+ lines)

**Use Cases:**
- Development and testing environments
- CI/CD pipelines
- OpenStack API compatibility testing
- Edge computing deployments
- Single-node cloud platforms

**Getting Started:**
```bash
git clone https://github.com/cobaltcore-dev/lightstack.git
cd lightstack
make build
./bin/lightstack --config config/lightstack.yaml
```

**Next Steps:**
See `docs/README.md` for quick start guide and `docs/REAL_LIBVIRT_MODE.md` for KVM setup.

---

**Legend:**
- **Added**: New features
- **Changed**: Changes to existing functionality
- **Deprecated**: Features that will be removed in future versions
- **Removed**: Removed features
- **Fixed**: Bug fixes
- **Security**: Security fixes

---

[1.0.0]: https://github.com/cobaltcore-dev/lightstack/releases/tag/v1.0.0
[Unreleased]: https://github.com/cobaltcore-dev/lightstack/compare/v1.0.0...HEAD

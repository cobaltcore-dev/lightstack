# AGENTS.md

Guidance for any coding agent (Claude Code, Codex, Cursor, …) working in this repository.
For deeper Claude Code-specific guidance see `CLAUDE.md`; contribution process: `docs/CONTRIBUTING.md`.

## What this is

Lightstack is a single Go binary that reimplements the five core OpenStack services
(Keystone, Nova, Neutron, Cinder, Glance) plus a Placement stub and an EC2-compatible
metadata service — inspired by how K3s simplified Kubernetes. One process, one database
(PostgreSQL, or one SQLite file on a single node), zero message queues, synchronous APIs.

**SPEC-000: OpenStack API compliance is priority zero.** Upstream OpenStack behavior is the
reference implementation — never invent semantics. If Lightstack and upstream disagree,
Lightstack is wrong. All other specifications must comply with SPEC-000
(`docs/specs/SPEC-000-COMPLIANCE-ADDENDUM.md`).

One process, seven HTTP listeners: Keystone `:35357`, Nova `:8774`, Neutron `:9696`,
Cinder `:8776`, Glance `:9292`, Placement `:8778`, Metadata `:8775` (unauthenticated).

Each service supports **stub mode** (fake data, no external dependencies — default, works on
macOS) and **real mode** (libvirt, netlink, Ceph RBD, S3 — Linux only), selected per service in
`config/lightstack.yaml` (`nova.libvirt_mode`, `neutron.networking_mode`,
`cinder.storage_mode`, `glance.storage_mode`). Storage modes may be comma-separated hybrids
(`local,rbd`). Note: the `rate_limiting.*` config block is **dead config** — no code reads it.

## Repo map

| Path | Contents |
|------|----------|
| `cmd/lightstack/` | Main binary: server plus subcommands `cleanup` (SPEC-010 teardown), `console-tokens` (SPEC-021), `healthcheck` (SPEC-013) |
| `cmd/lightstack-migrate/` | Standalone migration binary |
| `internal/<service>/` | One package per OpenStack service: `keystone`, `nova`, `neutron`, `cinder`, `glance`, plus `placement`, `metadata` |
| `internal/common/` | Config loading, error helpers/pagination, `BaseURL`, endpoint `scheme`, SQL builder, roles |
| `internal/database/` | `database.DB` — one interface over pgxpool (PostgreSQL) or `modernc.org/sqlite`; models, `WithTx` transactions, migration view wiring (golang-migrate) |
| `pkg/paths/` | `state_path` resolution (node-local state root, default `/var/lib/lightstack`) |
| `pkg/hypervisor`, `pkg/networking`, `pkg/storage` | libvirt, netlink/VXLAN, and storage backends (local/RBD/S3) |
| `test/contract/` | gophercloud contract tests — the OpenStack API compliance gate |
| `test/*.sh`, `test/terraform/` | Bash integration suites (OpenStack CLI) and Terraform conformance |
| `docs/specs/NNN-*/` | Feature specs: `spec.md`, `plan.md`, `tasks.md`, `contracts/`, `checklists/` |
| `docs/adr/` | Architecture decision records |
| `docs/review/` | Comprehensive review reports (fix loops run until CLEAN) |
| `charts/lightstack/`, `charts/horizon/` | Helm charts |
| `deployments/` | Docker compose stacks, horizon config, systemd units |
| `migrations/` | Backend-specific 001 baselines and immutable release migrations; pending changes are timestamped fragments in `migrations/next/` (see `migrations/README.md`) |
| `.specify/` | Spec-kit scripts and templates, plus `.specify/memory/constitution.md` (the governing constitution, six principles), that back the spec workflow |
| `.claude/` | Claude Code commands/memory — `.claude/memory/constitution.md` is the generic spec-kit boilerplate, **not** the governing document |

## Ground truth commands

```bash
make build          # Build bin/lightstack and bin/lightstack-migrate
make lint           # golangci-lint (pinned via tools/ module)
make test           # Unit tests (excludes test/contract)
make test-contract  # gophercloud contract tests — needs a RUNNING server
                    #   (docker compose -f deployments/docker-compose.yml up -d, or make run)
make chart-test     # Helm lint + template + unittest (needs helm + helm-unittest; make install-tools)
```

DB-backed tests use `LIGHTSTACK_TEST_DB_URL`. PostgreSQL needs an existing, disposable
database the harness may migrate; SQLite creates a fresh file per package. Never use a
production database. `make test` runs the scratch-database migration suite first, then
the remaining packages serially on PostgreSQL because they share tables. SQLite packages run
in parallel with separate files.

```bash
make db-up
# Create the disposable PostgreSQL database once.
docker exec lightstack-postgres psql -U lightstack -c 'CREATE DATABASE lightstack_test'
LIGHTSTACK_TEST_DB_URL=postgres://lightstack:secret@localhost:5432/lightstack_test make test
# Or run on fresh SQLite files:
LIGHTSTACK_TEST_DB_URL=sqlite:///tmp/lightstack-tests/test.db make test
make migrate # apply the backend-specific migration view; DB_URL selects the database
```

Without `LIGHTSTACK_TEST_DB_URL`, DB-backed unit tests skip. A configured database that
cannot be opened or migrated fails the run (`internal/database/dbtest`).

The server refuses empty or known-default JWT/admin secrets. Real deployments set
`LIGHTSTACK_JWT_SECRET` and `LIGHTSTACK_ADMIN_PASSWORD`; isolated test stacks and `make run`
explicitly opt into the canned configuration with `LIGHTSTACK_ALLOW_INSECURE_DEFAULT_SECRET=1`.

## Hard rules

- **DCO sign-off on every commit**: `git commit -s`, `Signed-off-by: Name <name@sap.com>`.
  The "SAP Sign-off Check" CI job rejects any PR commit missing a valid `@sap.com` trailer.
- **Conventional commits**: `feat(nova): …`, `fix(cinder): …`, `refactor(glance): …`,
  `docs`, `test`, `chore`.
- **Branches**: `main`, `release/*`, `stable*`, and `releases*` are protected — work on PR
  branches only, and a PR into a protected branch needs one approving review (ruleset 2339824).
- **API changes need contract tests**: any endpoint added or behavior changed gets a test in
  `test/contract/` (gophercloud). This is the SPEC-000 gate CI runs.
- **Tenant isolation and admin-only surfaces are security-critical** — see
  `docs/specs/022-project-tenant-isolation/` and `docs/specs/023-tenant-scoping-authz/`.
  Resources are scoped by `project_id`; the `admin` role override and `?all_tenants` follow
  upstream `admin_or_owner` semantics. Do not loosen scoping predicates.
- **Never commit secrets** (JWT secrets, passwords, keys). The seeded `admin`/`secret`
  credentials are development-only defaults.

## Working agreements

- **Significant features follow the spec pattern** (`docs/specs/README.md`): a numbered
  `docs/specs/NNN-name/` directory with `spec.md` → `plan.md` → `tasks.md` → implementation →
  validation. Read the spec covering the code you touch before changing it.
- **Expect review-fix loops**: comprehensive reviews (`docs/review/`) produce findings that are
  fixed and re-reviewed until the report is CLEAN. Budget for iteration.
- **Changelog entries** for user-visible changes (`CHANGELOG.md`).
- **Never edit an applied migration's meaning** — add timestamped fragments with
  `make migration-fragment`; freeze them into one migration per release with
  `make migrations-freeze`. Numbered migrations on main are immutable.
- Prefer the shared helpers over re-implementations: `common.BaseURL`, `common.HasRole`,
  `nova.targetInstance`, `database.WithTx`. The recurring review finding is "the right shared
  thing exists and one caller bypasses it."
- **Test-first**: write the failing test (unit, contract, or integration script) before the
  implementation; confirm it fails, then make it pass.
- Errors: wrap with `fmt.Errorf("...: %w", err)` and surface HTTP errors via the helpers in
  `internal/common/error_helpers.go` — never leak raw error strings to API clients.

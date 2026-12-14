# Implementation Plan: `api_version` — select the actual or previous OpenStack release

**Branch**: `feature/673` | **Date**: 2026-12-14 | **Spec**: [spec.md](spec.md)
**Input**: Feature specification from `docs/specs/036-api-version-switch/spec.md` (cobaltcore-dev/cloud-storage#673, epic #672)

## Summary

Six services write their advertised versions into their own handlers, seven places in all (Identity
has two). This feature moves every one of them into one table, `internal/apiversion`, with one entry
per OpenStack release, and adds the setting that selects an entry:

1. **The table.** `Release` entries for `2026.2 Hibiscus` and `2026.1 Gazpacho`, each holding every
   version-document field that can differ between releases. Today's values, written once and shared.
   The entries are named `actual` and `previous`; a newer release swaps their names.
2. **The setting.** `api_version` in the config, `LIGHTSTACK_API_VERSION` over it, `actual` by
   default, anything else refused at load. One startup log line names the value and its release.
3. **The read path.** Each service constructor takes the entry after the database. Compute's
   middleware becomes a service method that reads the range, resolves the request's microversion once
   and stores it for the gates.
4. **No visible change**, except Block Storage's root document: `3.70` → `3.71`, as `/v3` already says.
5. **Around it.** The chart value `apiVersion`, CI once per value, constitution 2.0.0, docs.

**Size:**
- 1 new package (`internal/apiversion`: table, types, `Select`, tests);
- 7 version sites rewritten to read the entry;
- 6 constructors gain a parameter: 7 production call sites and 76 test call sites;
- Nova's `microversion` type moves to the new package;
- 1 config field with 1 environment override;
- chart: 1 value, 1 schema property, 1 guard;
- CI: 3 jobs become matrices;
- 1 constitution amendment;
- 5 docs.

No new module, no schema change, no migration.

## Technical Context

**Language/Version**: Go 1.27.3 (`go.mod`). Helm 3.12+ chart templates, JSON Schema draft-07. GitHub
Actions YAML. Markdown.
**Primary Dependencies**: gin, `gopkg.in/yaml` (existing config loading), gophercloud v1.14.1 (contract
tests), helm-unittest. **No new module.**
**Storage**: none. The table is compiled in; the database is untouched (FR-013, FR-014).
**Testing**: `go test` on PostgreSQL and SQLite via `LIGHTSTACK_TEST_DB_URL` (the services' existing
tests change constructor calls only). New tests: `internal/apiversion` (no database), per-service
version-document tests (stub, no database for the documents), `internal/common/config_test.go`,
`cmd/lightstack/startup_refusal_test.go` (builds and runs the binary), helm-unittest, and one contract
test, `test/contract/version_table_test.go`.
**Target Platform**: Linux server; stub mode suffices for every check.
**Project Type**: single Go binary (web service) plus its Helm chart.
**Performance Goals**: none new. Compute parses the requested microversion once per request instead
of once per gate.
**Constraints**:
- advertised values unchanged for both names, Block Storage's root aside (FR-011);
- no process-wide handle (ADR-001); the entry arrives by constructor (FR-008);
- validation before anything listens or opens the database (FR-003);
- every accepted value spelled once in Go (`apiversion.Names()`); the chart schema's copy is held
  equal by a test.
**Scale/Scope**:
- new: `internal/apiversion/{apiversion.go, table.go, microversion.go, network_extensions.go}` and
  their tests;
- changed, production: `internal/common/config.go`, `cmd/lightstack/main.go`,
  `internal/teardown/teardown.go`, `internal/nova/{handlers.go, microversion.go}`,
  `internal/cinder/volumes.go`, `internal/glance/images.go`, `internal/keystone/handlers.go`,
  `internal/neutron/network.go`, `internal/placement/placement.go`;
- changed, tests: the 76 constructor calls, `internal/nova/microversion_test.go` (contexts now pass the
  middleware), `internal/common/config_test.go`, `cmd/lightstack/startup_refusal_test.go`;
- chart: `values.yaml`, `values.schema.json`, `templates/_helpers.tpl`, `tests/api_version_env_test.yaml`
  (new), `tests/config_render_test.yaml`, `tests/extra_env_reserved_test.yaml`, `tests/extra_env_test.yaml`
  and `tests/tls_test.yaml` (their env counts);
- CI and compose: `.github/workflows/ci.yml`, `deployments/docker-compose.yml`, `config/lightstack.yaml`;
- docs: `.specify/memory/constitution.md`, `docs/CONFIGURATION.md`, `README.md`,
  `charts/lightstack/CONTRACT.md`, `docs/UPGRADING.md`, `CLAUDE.md`.

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| Article / gate | Verdict | Note |
|---|---|---|
| I. API compatibility | PASS | No client-visible change except Block Storage's root maximum, which now matches upstream (one maximum in both documents). No divergence is introduced. The feature amends Article I itself (below). |
| II. Synchronous operations | PASS | Configuration and static data only; no request does new work. |
| III. Fail-fast | PASS | An unknown value stops every entry point at configuration load, naming the accepted values. |
| IV. Multi-mode | PASS | Mode-independent; stub and real serve the same documents. |
| V. Project isolation | PASS | Version documents are unauthenticated and unchanged; no project data is touched. |
| VI. Single binary | PASS | The table is compiled in; there is no new file to deploy. |
| Forbidden patterns | PASS | No queue, no global handle, no fallback to stub. |
| Test-first | PASS | RED, in order: `apiversion` tests (package missing), config and startup refusal tests, Block Storage root `3.71`, synthetic-entry tests per service (constructors lack the parameter), chart tests. Characterisation tests of today's documents pass before the change on purpose: they guard it. |
| Governance: amendments | **APPROVED** (2026-12-15) | Article I's target changes from Flamingo to "the two newest stable releases, selected by `api_version`", a MAJOR amendment (1.6.0 → 2.0.0, research R9). The governance section asks for user approval of breaking changes and a migration plan; the migration plan is the `docs/UPGRADING.md` entry. Approved at the branch review; applied as T048. |

**Post-design re-check**: unchanged. The design adds one package and one constructor parameter per
service. It adds no project, abstraction layer or runtime dependency. The middleware still runs ahead of
every `/v2.1` handler, as SPEC-025 required.

## Project Structure

### Documentation (this feature)

```text
docs/specs/036-api-version-switch/
├── spec.md
├── plan.md              # this file
├── research.md          # R1–R12
├── data-model.md        # the table's entities
├── quickstart.md        # manual verification
├── contracts/
│   ├── configuration.md     # api_version, LIGHTSTACK_API_VERSION, startup line, chart value
│   └── version-documents.md # every document, header and refusal, and the one change
├── checklists/
│   └── requirements.md
└── tasks.md             # next phase
```

### Source Code (repository root)

```text
internal/apiversion/            # NEW — leaf package, imports no other internal package
├── apiversion.go               # Release, Version, Network, Extension; Select, Names
├── microversion.go             # Microversion (moved from internal/nova): AtLeast, String, ParseMicroversion
├── table.go                    # shared values, the entries actual and previous
├── network_extensions.go       # alias → text, ExtensionsOf
├── apiversion_test.go          # Select, invariants, BlockStorage single maximum
├── microversion_test.go        # moved ordering/parse cases
└── chart_schema_test.go        # Names() == values.schema.json enum

internal/common/config.go       # APIVersion, LIGHTSTACK_API_VERSION, normalise + validate
cmd/lightstack/main.go          # Select, log line, entry to 6 constructors, Identity root closure
internal/teardown/teardown.go   # entry to neutron.NewService
internal/nova/                  # handlers.go (constants gone, docs), microversion.go (svc middleware, context value)
internal/cinder/volumes.go      # GetVersions (3.70 → entry), GetVersionV3
internal/glance/images.go       # GetVersions, GetVersionV2
internal/keystone/handlers.go   # GetVersion
internal/neutron/network.go     # GetVersion, ListVersions, ListExtensions
internal/placement/placement.go # constants gone, both documents
internal/<svc>/version_documents_test.go  # NEW per service: today's documents × 2 names, synthetic entry

charts/lightstack/              # values.yaml, values.schema.json, _helpers.tpl, 2 test files
.github/workflows/ci.yml        # matrix on contract-tests, contract-tests-sqlite, integration-tests
deployments/docker-compose.yml  # pass LIGHTSTACK_API_VERSION through
config/lightstack.yaml          # api_version: actual, commented
test/contract/version_table_test.go  # NEW — live documents == Select($LIGHTSTACK_API_VERSION)
```

**Structure Decision**: The existing single-binary layout. One new package under `internal/` holds the
table (research R1). Everything else changes in place.

## Design notes

**Compute** (research R6). `svc.microversionMiddleware()` replaces `MicroversionMiddleware()`
(`internal/nova/handlers.go:390`). It reads and parses the header once: absent, `latest` and
unparseable resolve to the maximum; a parsed version outside the range → `406` with both headers;
otherwise the version is stored with `c.Set` under one key, echoed in the headers, and `c.Next()`.
The former range-check, resolve and applied-version helpers fold into it (branch review SRC-1).
`requestedMicroversion(c)` reads the stored version; with none it returns the zero microversion, so
every gate stays closed. The tests in `internal/nova/microversion_test.go` that build bare contexts
(`mvCtx`) go through a helper that runs the middleware of a service built with the entry under test.

**Network extensions** (R2). `ListExtensions` renders `apiversion.ExtensionsOf(svc.release.Network.Extensions)`
into today's entry shape (`alias`, `name`, `description`, `updated`, `links: []`). The nine entries'
text moves verbatim, and so do their comments (the SPEC-033 and SPEC-020 notes).

**Identity root** (R7). The closure keeps its `localhost` link and reads `release.Identity`.

**Block Storage** (FR-011). Both documents render `svc.release.BlockStorage`; the root's `3.70`
disappears with its literal.

**Startup** (contract `configuration.md`). `LoadConfig` selects the entry once, into `cfg.Release` →
`log.Printf("API version: %s (OpenStack %s)", …)` → the entry to every constructor.

**CI** (R10). Matrix value → `LIGHTSTACK_API_VERSION`. Compose passes it through; the SQLite job checks
the startup line in its log; artifact names carry the value.

## Complexity Tracking

No violations to justify. The MAJOR constitution amendment is the one item for review; it is a
governance requirement, not a complexity exception.

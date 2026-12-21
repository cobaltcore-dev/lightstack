# Tasks: `api_version` — select the actual or previous OpenStack release

**Input**: `docs/specs/036-api-version-switch/`: plan.md, spec.md (US1–US5, FR-001–FR-019),
research.md (R1–R12), data-model.md, contracts/configuration.md, contracts/version-documents.md,
quickstart.md
**Branch**: `feature/673` (based on `fb73774`) · **Ticket**: cobaltcore-dev/cloud-storage#673 (epic #672)

**Tests**: required. Constitution Article III is non-negotiable, and FR-016/FR-017 name the tests. The
user approves the test strategy first (T003). Each phase then writes its tests and records them failing
before its implementation tasks. Database-backed packages run on **both** backends:
- PostgreSQL: `make db-up`, then
  `LIGHTSTACK_TEST_DB_URL='postgres://lightstack:secret@localhost:5432/lightstack?sslmode=disable'`
- SQLite: `LIGHTSTACK_TEST_DB_URL='sqlite:///tmp/ls-test/t.db'`

Use `go test -p 1` across packages (parallel packages race on the seeded project).

**Story order**: US1 (the setting) and US2 (the read path) are both P1. US1 comes first, because US2's
startup wiring resolves the entry that US1 validates. US3 checks the table's editability on top of US2.
US4 (chart) and US5 (same database) need only US1, so they can run beside US2. CI, the constitution and
the docs come last.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: parallel-safe: different files, no dependency on an incomplete task
- **[Story]**: US1–US5 from spec.md

## Conventions for every test task

- `testRelease` is the `actual` entry, `apiversion.Select("actual")`. Each package defines it once in
  a `_test.go` file and passes it wherever a constructor needs an entry.
- `apiversiontest.Synthetic()` (package `internal/apiversion/apiversiontest`, a test-helper package
  like `internal/database/dbtest`, so the production package exports no test helper) returns an entry in which **every** value differs from today's:
  - Identity `v9.1`/`SUPPORTED`;
  - Compute `v2.1`/`SUPPORTED`, `2.3`–`2.50`;
  - Network `v2.0`/`SUPPORTED`, extensions `["router", "quotas"]`;
  - Block Storage `v3.0`/`SUPPORTED`, `3.5`–`3.60`, updated `2030-01-01T00:00:00Z`;
  - Image `[{v2.17, CURRENT}, {v2.16, SUPPORTED}]`;
  - Placement `v1.0`/`SUPPORTED`, `1.2`–`1.30`.

  A handler that still holds a literal fails against it (FR-012, SC-003).
- "Today's document" means the JSON recorded in T001's notes, compared after decoding (key order
  ignored, every key and value equal). The one deliberate difference is Block Storage's root
  `"version": "3.71"` (FR-011).
- Every assertion message names the request, the entry (`actual`, `previous`, `synthetic`) and the body.

---

## Phase 1: Setup

- [X] T001 Record the baseline on `fb73774`:
  - Run `go test -p 1 ./... -count=1` on both backends, and `helm unittest charts/lightstack`. Record
    any failures that already exist under *Notes*.
  - Then `make build`, start `./bin/lightstack --config config/lightstack.yaml` (stub mode), and record
    under *Notes* the exact body of each of the 12 documents: `:35357/`, `:35357/v3`, `:8774/`,
    `:8774/v2.1`, `:9696/`, `:9696/v2.0`, `:8776/`, `:8776/v3`, `:9292/`, `:9292/v2`, `:8778/`,
    `:8778/v1`. Also record `GET :9696/v2.0/extensions` (with a token from
    `openstack token issue -f value -c id`) and the two `OpenStack-API-*` headers of `GET :8774/v2.1`.
  - These are the literals the version-document tests compare against.
- [X] T002 Create `internal/apiversion/apiversion.go` with only the package documentation: what the
  table is, that it is the only place an advertised version is written (FR-012), and how a service
  ticket changes a value for one release: replace the shared variable in that release's entry with its
  own (research R3).

---

## Phase 2: Foundational — the table package

**Purpose**: `internal/apiversion` with its types, table, `Select`, `Names` and the moved
`Microversion`. Every story reads it.

- [X] T003 **Approval**: present the test strategy to the user, and wait for approval before any
  test is written. It covers:
  - the test files of T004–T005, T011–T012, T018–T024, T035, T037–T038, T041, T043;
  - the synthetic entry;
  - the characterisation literals from T001;
  - the contract test T040.
- [X] T004 [P] RED: write `internal/apiversion/apiversion_test.go`:
  - `Select("")` and `Select("actual")` return the entry named `2026.2 Hibiscus`;
    `Select("previous")` returns `2026.1 Gazpacho`.
  - `Select("Actual")` and `Select("bogus")` return an error whose text is exactly
    `api_version "<v>" is not valid; accepted values: actual, previous`.
  - `Names()` is `["actual", "previous"]`.
  - For both entries: every value equals today's, as in data-model.md's table, including Block
    Storage `3.0`–`3.71`.
  - For both entries and for `Synthetic()`: where `Max` is non-zero, `Max.AtLeast(Min)` holds; every `Network.Extensions` alias has text (`ExtensionsOf` returns as many
    entries as it is given, in order, and none with empty `Name`); every `Version` has a non-empty
    `ID` and `Status`.
  - `ExtensionsOf([]string{"router", "security-group"})` returns those two, in that order, with the
    text moved from `internal/neutron/network.go:370`.
- [X] T005 [P] RED: write `internal/apiversion/microversion_test.go` by moving the parse and ordering
  cases out of `internal/nova/microversion_test.go`:
  - `2.9` < `2.21` < `2.45` < `2.100`;
  - `"2"`, `"a.b"`, `"-1.2"` and `"2.x"` do not parse;
  - `String()` round-trips.

  Delete the moved cases from the nova file; keep there everything that exercises gates, the
  middleware or the headers.
- [X] T006 Run `go test ./internal/apiversion/` and record the RED under *Notes* (the package has no
  types yet: build failure).
- [X] T007 Write `internal/apiversion/microversion.go`: move `microversion` from
  `internal/nova/microversion.go:46-75` as the exported `Microversion{Major, Minor int}`, with methods
  `AtLeast` and `String` and the function `ParseMicroversion`. Move the explanatory comment block on
  why a microversion is not a decimal along with it.

  In `internal/nova/microversion.go`:
  - declare `type microversion = apiversion.Microversion`;
  - replace `parseMicroversion` with `apiversion.ParseMicroversion` and `.atLeast` with `.AtLeast`;
  - change any `.major`/`.minor` access to `.Major`/`.Minor`.

  The gate variables (`microversion{2, 21}` …) compile unchanged.
- [X] T008 Add the types and functions to `internal/apiversion/apiversion.go`:
  - `Version`, `Network`, `Extension` and `Release`, as data-model.md defines them;
  - `Names()`;
  - `Select(name string) (Release, error)`: `""` and `actual` give the `actual` entry, `previous` the
    `previous` entry, and anything else the error text built from `Names()`;
  - `ExtensionsOf(aliases []string) []Extension`, which panics on an alias without text. The T004
    invariant makes that unreachable.
- [X] T009 Write `internal/apiversion/table.go` and `internal/apiversion/network_extensions.go`:
  - `table.go`: one package variable per shared value (`identity`, `compute`, `network`,
    `blockStorage`, `image`, `placement`) holding today's values (T001), with Block Storage's maximum
    `3.71`. Then `hibiscus` and `gazpacho`, both referencing every shared variable. Then the single
    line `var actual, previous = hibiscus, gazpacho` with its comment (research R3). *(Superseded
    during implementation, at the user's request: the entries are now named `actual` and `previous`,
    with no mapping line; see Notes.)*
  - `network_extensions.go`: the nine extensions' `name`, `description` and `updated`, verbatim from
    `internal/neutron/network.go:370-455`, keyed by alias, with their comments (SPEC-020 T043,
    SPEC-033 FR-050/FR-051).
  - Write `internal/apiversion/apiversiontest/synthetic.go` with `Synthetic()` as the conventions
    above describe.
- [X] T010 GREEN: `go test ./internal/apiversion/ ./internal/nova/ -count=1` on both backends, and
  `go vet ./...`. Record under *Notes*.

---

## Phase 3: User Story 1 — The operator picks the release (P1) 🎯 MVP

**Goal**: `api_version` / `LIGHTSTACK_API_VERSION` select an entry, an unknown value stops every entry
point, and startup names the release.
**Independent test**: quickstart §2.

### Tests (RED first)

- [X] T011 [P] [US1] RED: in `internal/common/config_test.go`, add a table test over `LoadConfig` with
  a temporary file. Cases (file value, environment value → result):
  - `absent`/unset → `actual`;
  - `""`/unset → `actual`;
  - `previous`/unset → `previous`;
  - `previous`/`actual` → `actual`;
  - `previous`/`""` → `previous`;
  - `actual`/`bogus` → error;
  - `Actual`/unset → error;
  - `bogus`/`previous` → `previous` (the environment replaces the bad file value before validation).

  Each error equals `api_version "<v>" is not valid; accepted values: actual, previous`.
  Use `t.Setenv`.
- [X] T012 [P] [US1] RED: in `cmd/lightstack/startup_refusal_test.go`:
  - Add to `TestStartupRefusals`' table:
    - a config with `api_version: bogus` → refused with `api_version "bogus" is not valid; accepted
      values: actual, previous`;
    - `LIGHTSTACK_API_VERSION=bogus` over a valid file → the same message.
  - Add `TestStartupLogsAPIVersion`. It runs the server entry point with the file's helper `run`
    and an unreachable PostgreSQL URL (`postgres://x:y@127.0.0.1:1/x?sslmode=disable&connect_timeout=1`),
    so startup fails at `database.Open`, right after the line under test. (A missing SQLite file would
    not stop the server, which creates it.) Three runs:
    - no setting → output contains `API version: actual (OpenStack 2026.2 Hibiscus)`;
    - `LIGHTSTACK_API_VERSION=previous` → `API version: previous (OpenStack 2026.1 Gazpacho)`;
    - `api_version: previous` in the file → the same.
- [X] T013 [US1] Run T011 and T012 and record the RED under *Notes*.

### Implementation

- [X] T014 [US1] In `internal/common/config.go`:
  - add `APIVersion string \`yaml:"api_version"\`` to `Config` with a comment naming the two values and
    the environment override;
  - in `LoadConfig`, beside the other overrides (`:294-335`), apply `LIGHTSTACK_API_VERSION` when it is
    non-empty;
  - after the overrides, set an empty value to `actual` and validate it with `apiversion.Select`,
    returning its error unwrapped (the message is the contract).
- [X] T015 [US1] In `cmd/lightstack/main.go`, right after `loadConfig` (`:73`) and before
  `database.Open` (`:104`), resolve the entry with `release, err := apiversion.Select(cfg.APIVersion)`.
  Return the error if there is one (unreachable after `LoadConfig`, but not swallowed), and log
  `log.Printf("API version: %s (OpenStack %s)", cfg.APIVersion, release.Name)`.
- [X] T016 [P] [US1] In `config/lightstack.yaml`, add `api_version: actual` at the top level, commented
  as `contracts/configuration.md` shows.
- [X] T017 [US1] GREEN: `go test ./internal/common/ ./cmd/lightstack/ -count=1`. Also run
  `./bin/lightstack-migrate -config <file with api_version: bogus> up`: it is refused with the same
  message (research R4). Record under *Notes*.

---

## Phase 4: User Story 2 — Clients see versions from one table, unchanged (P1)

**Goal**: every version document, Compute's headers and its `406` come from the selected entry; the
documents equal today's except Block Storage's root maximum.
**Independent test**: quickstart §3; the tests below for `actual`, `previous` and `Synthetic()`.

### Tests (RED first)

Each test builds the service with `NewService(<db>, <entry>, …)` (the new signature, research R5),
registers its routes on a `gin.New()` engine, and requests the documents with `httptest`. It runs once
per entry: `actual` and `previous` (compared with today's document) and `Synthetic()` (compared field by
field with the synthetic values). Each file is new and independent.

- [X] T018 [P] [US2] RED: `internal/nova/version_documents_test.go`:
  - `GET /` and `GET /v2.1`: the documents, and both headers on `/v2.1`.
  - `GET /v2.1/flavors`:
    - with `OpenStack-API-Version: compute <Max>` → `200`, `OpenStack-API-Version: compute <Max>`,
      `OpenStack-API-Minimum-Version: compute <Min>`;
    - with `<Max+1>` and `<Min−1>` (synthetic: `2.51`, `2.2`) → `406`, the message
      `Version <v> is not supported by the API. Minimum is <Min> and maximum is <Max>.`, and both headers.
  - Without a header, the applied version is `<Max>`.

  Use `newNovaTestRouter`'s auth stub.
- [X] T019 [P] [US2] RED: in `internal/nova/microversion_test.go`, replace `mvCtx` by a helper
  `negotiated(t, rel apiversion.Release, header, value string) *gin.Context`. It runs the service's
  middleware on a recorder context and returns the context.
  - Every gate test (`wantsDeletedInstanceActions`, `wantsCreateImageIDInBody`, the 2.40/2.75 gates)
    goes through it.
  - Replace `novaMinVersion`/`novaCurrentVersion` with `testRelease.Compute.Min.String()`/`.Max.String()`.
  - Add: a bare context (no middleware) gives the zero microversion, so every gate is false.
  - Add: with `Synthetic()`, an absent header resolves to `2.50`, so `wantsCreateImageIDInBody` is true
    and the `2.75` gate false.
- [X] T020 [P] [US2] RED: `internal/cinder/version_documents_test.go`, for `GET /` and `GET /v3`.
  - `actual`/`previous`: the root asserts `"version": "3.71"` and every other field as today.
  - Synthetic: `3.60`, `3.5`, `SUPPORTED`, `2030-01-01T00:00:00Z` in both documents.
- [X] T021 [P] [US2] RED: `internal/glance/version_documents_test.go`, for `GET /` and `GET /v2`. The
  synthetic case expects two elements in the root list, in order. For `/v2`, it expects the first
  listed version (the `CURRENT` one) as today's single `version` object.
- [X] T022 [P] [US2] RED: `internal/keystone/version_documents_test.go`, for `GET /v3`, and
  `cmd/lightstack/identity_root_test.go`, for the root:
  - build the server with
    `createKeystoneServer(cfg, keystone.NewService(nil, rel, auth), auth, health.New(zerolog.Nop()), rel)`,
    where `auth := keystone.NewAuthService(nil, "test", time.Hour)`;
  - request `GET /` through `srv.Handler`;
  - the link stays `http://localhost:<cfg.Keystone.Port>/v3`.
- [X] T023 [P] [US2] RED: `internal/neutron/version_documents_test.go`:
  - `GET /` and `GET /v2.0`;
  - `GET /v2.0/extensions` with the package's test auth: for `actual`/`previous`, today's nine entries
    in order; for `Synthetic()`, exactly `router` then `quotas`, each with its full text and
    `links: []`.
- [X] T024 [P] [US2] RED: `internal/placement/version_documents_test.go`, for `GET /` and `GET /v1`.
  The package has no tests yet, and none needs a database.
- [X] T025 [US2] Run T018–T024 and record the RED under *Notes*. Expected:
  - build failures, because the constructors lack the entry parameter;
  - once those compile: Block Storage's root `3.70`, and every synthetic case.

### Implementation

- [X] T026 [US2] Constructors, research R5: add `release apiversion.Release` as the parameter after the
  database (for Placement, the only one), stored as `svc.release`, to:
  - `nova.NewService` (`internal/nova/handlers.go:107`);
  - `cinder.NewService` (`internal/cinder/volumes.go:53`);
  - `glance.NewService` (`internal/glance/images.go:52`);
  - `keystone.NewService` (`internal/keystone/handlers.go:25`);
  - `neutron.NewService` (`internal/neutron/network.go:106`);
  - `placement.NewService` (`internal/placement/placement.go:19`).

  Update the 7 production call sites: `cmd/lightstack/main.go:146`, `:153`, `:175`, `:295`, `:318` and
  `:401` pass `release` (T015), and `internal/teardown/teardown.go:114` resolves it with
  `apiversion.Select(cfg.APIVersion)` and returns the error. Add `release apiversion.Release` to
  `createKeystoneServer` (`cmd/lightstack/main.go:796`).
- [X] T027 [US2] Update the 76 test call sites to pass `testRelease`, one package at a time, and define
  `testRelease` once per package. Count them before and after with
  `grep -rnF '<pkg>.NewService(' --include='*_test.go' .` plus in-package
  `grep -rn '[^.a-zA-Z]NewService(' --include='*_test.go' internal/<pkg>`. The expected counts are
  nova 22, cinder 17, glance 3, keystone 12, neutron 22. Run `go vet ./...`.
- [X] T028 [US2] Compute, research R6, in `internal/nova/microversion.go` and
  `internal/nova/handlers.go`:
  - Delete `novaMinVersion`/`novaCurrentVersion` (`handlers.go:58-61`).
  - Turn `MicroversionMiddleware()` into `func (svc *Service) microversionMiddleware() gin.HandlerFunc`,
    registered at `handlers.go:390`. It:
    - checks the range against `svc.release.Compute.Min`/`.Max` (`negotiatedVersionOutOfRange` takes
      them as parameters);
    - sets both headers from them on the `406`;
    - otherwise resolves the requested microversion once (absent, `latest` or unparseable → `Max`) and
      stores it with `c.Set(microversionKey, v)`, then sets the headers as today.
  - `requestedMicroversion(c)` returns the stored value, or the zero `microversion` when there is
    none. Delete the `microversionDeletedInstanceActions` fallback (`:118-120`) and update the
    function's comment to say why no value means every gate closed.
  - `ListVersions` and `GetVersion` (`handlers.go:514`, `:538`) render `svc.release.Compute`.
- [X] T029 [P] [US2] Block Storage: `GetVersions` and `GetVersionV3` (`internal/cinder/volumes.go:3068`,
  `:3098`) render `svc.release.BlockStorage`: `id`, `status`, `version` = `Max.String()`,
  `min_version` = `Min.String()`, `updated`. Links and media types stay as they are.
- [X] T030 [P] [US2] Image: `GetVersions` (`internal/glance/images.go:172`) renders one element per
  `svc.release.Image` entry. `GetVersionV2` (`:193`) renders the first. Links are unchanged.
- [X] T031 [P] [US2] Identity:
  - `GetVersion` (`internal/keystone/handlers.go:176`) renders `svc.release.Identity`;
  - the root closure in `createKeystoneServer` (`cmd/lightstack/main.go:818`) renders
    `release.Identity` and keeps its link.
- [X] T032 [P] [US2] Network:
  - `GetVersion` and `ListVersions` (`internal/neutron/network.go:337`, `:355`) render
    `svc.release.Network.Version`;
  - `ListExtensions` (`:370`) renders `apiversion.ExtensionsOf(svc.release.Network.Extensions)` in
    today's entry shape, with the text and comments gone from this file (moved in T009).
- [X] T033 [P] [US2] Placement: delete `placementMinVersion`/`placementMaxVersion`
  (`internal/placement/placement.go:13-16`). `GetVersions` and `GetVersion` render
  `svc.release.Placement`.
- [X] T034 [US2] GREEN:
  - `go test -p 1 ./... -count=1` on both backends; T018–T024 pass for all three entries.
  - FR-012 by grep: `grep -rnE '"(2\.90|2\.1|3\.7[01]|3\.0|1\.40|1\.0|v3\.14|v2\.9|v2\.0|v2\.1|v3\.0|v1\.0)"' --include='*.go' internal cmd | grep -v _test.go | grep -v internal/apiversion/`.
    It must return no version-document value. Path segments such as `"/v2.1"` in routes and links are
    expected; record what remains and why under *Notes*.

---

## Phase 5: User Story 3 — A service ticket changes its values in one place (P2)

**Goal**: one release's value changes with one edit to that release's entry, and the mapping is one
line.
**Independent test**: T036.

- [X] T035 [US3] RED: in `internal/apiversion/apiversion_test.go`, add `TestSelectReturnsACopy`:
  - take `r, _ := Select("actual")` and change `r.Network.Extensions[0]`, `r.Image[0].ID` and
    `r.Compute.Max`;
  - assert that a fresh `Select("actual")` and `Select("previous")` still equal today's values.

  This fails while `Select` hands out the table's own slices: a service that changes its entry would
  change the table for every later reader, and the other release's entry with it, because shared
  values share their backing arrays.
- [X] T036 [US3] In `Select`, return the entry with its slices cloned (`slices.Clone` for
  `Network.Extensions` and `Image`). GREEN T035.

  Then do a dry run of SC-004 in a scratch copy (`go test -overlay`, so the worktree is untouched):
  - replace `Compute: compute` in `hibiscus` with its own `Version` whose `Max` is `2.104`;
  - run the T018 test's `actual` and `previous` cases.

  Record under *Notes* that only `table.go` changed, that `actual` advertises `2.104`, and that
  `previous` still advertises `2.90`.

---

## Phase 6: User Story 4 — The chart operator picks the release (P2)

**Goal**: `apiVersion` in the chart, validated and passed to every pod as `LIGHTSTACK_API_VERSION`;
`LIGHTSTACK_API_VERSION` refused in `extraEnv`.
**Independent test**: quickstart §5.

- [X] T037 [P] [US4] RED: write `charts/lightstack/tests/api_version_env_test.yaml`. In Deployment and
  DaemonSet mode, with and without `secrets.existingSecret`, the container's env holds
  `LIGHTSTACK_API_VERSION` with `actual` by default and `previous` when `apiVersion: previous`. In
  `config_render_test.yaml`, the rendered config holds no `api_version`; `apiVersion: bogus` →
  `failedTemplate` (schema). `extra_env_test.yaml` and `tls_test.yaml` count the variable among the
  always-set env entries.

  In `charts/lightstack/tests/extra_env_reserved_test.yaml`, add `extraEnv` with
  `LIGHTSTACK_API_VERSION` → `failedTemplate` whose message names the variable and `apiVersion`.
- [X] T038 [P] [US4] RED: write `internal/apiversion/chart_schema_test.go`. It reads
  `../../charts/lightstack/values.schema.json` and asserts that `properties.apiVersion.enum` equals
  `Names()` and that `default` is `actual`.
- [X] T039 [US4] Run `helm unittest charts/lightstack` and `go test ./internal/apiversion/`, and record
  the RED under *Notes*.
- [X] T040 [US4] Chart:
  - `charts/lightstack/values.yaml`: add a top-level `apiVersion: actual` with a comment naming both
    values and their releases, and that every node uses the one value.
  - `values.schema.json`: add the property `apiVersion` (`string`, enum, default, description).
  - `templates/_helpers.tpl`:
    - set `LIGHTSTACK_API_VERSION: {{ .Values.apiVersion | quote }}` in the shared pod template's
      `env`, so it reaches the pods under `secrets.existingSecret` too and a change rolls them;
      `lightstack.config` renders no `api_version`;
    - in the `extraEnv` loop (`:117`), refuse `LIGHTSTACK_API_VERSION` with its own message: it would
      override `apiVersion` silently; set `apiVersion` instead.
  - GREEN T037–T038.

---

## Phase 7: User Story 5 — Switching the release keeps the database (P3)

**Goal**: the same database serves both values; no migration runs on a switch.
**Independent test**: quickstart §4.

- [X] T041 [US5] RED→GREEN in `cmd/lightstack/startup_refusal_test.go` (it already builds the binary),
  as `TestAPIVersionSwitchKeepsDatabase`, on SQLite in a temporary directory:
  - Run `lightstack-migrate up` with `api_version: actual`, then again with
    `LIGHTSTACK_API_VERSION=previous`. Assert the second run prints `Database is already up to date`.
  - Assert the `applied_migrations` row count is the same after both.

  The test passes once US1 exists. Record it, with the reason no RED is expected (FR-014 holds by
  construction: the setting is not stored), under *Notes*.
- [X] T042 [US5] Contract check, done by hand once per value with the compose stack (quickstart §4):
  - create a network and a volume under `actual`;
  - restart with `previous` and list both;
  - switch back to `actual` and list them again.

  Record the commands and results under *Notes*.

---

## Phase 8: CI and the contract test (FR-017)

- [X] T043 [P] RED: write `test/contract/version_table_test.go`. It resolves
  `apiversion.Select(os.Getenv("LIGHTSTACK_API_VERSION"))`, fetches the 12 documents and
  `/v2.0/extensions` from the running stack, and compares every table field with the entry. It also
  checks the `OpenStack-API-*` headers of `GET /v2.1`. Run it against a stack built from `fb73774`
  and record the RED (Block Storage root) under *Notes*. Then run it against this branch: green for
  both values.
- [X] T044 `deployments/docker-compose.yml`: in the lightstack service's `environment`, add
  `LIGHTSTACK_API_VERSION: "${LIGHTSTACK_API_VERSION:-}"`, with a comment (empty = the file's value).
- [X] T045 `.github/workflows/ci.yml`:
  - Add `strategy: { fail-fast: false, matrix: { api_version: [actual, previous] } }` to
    `contract-tests`, `contract-tests-sqlite` and `integration-tests`.
  - Set `LIGHTSTACK_API_VERSION: ${{ matrix.api_version }}` in each job's `env`, so the compose stacks,
    the SQLite server and the contract tests all read it.
  - Suffix each job's `name` and its uploaded artifact names with `(${{ matrix.api_version }})`.
  - In `contract-tests-sqlite`, after *Wait for lightstack to be ready*, add a step that greps the
    server log for `API version: ${{ matrix.api_version }} (OpenStack ` and fails if the line is missing.
  - Leave the summary job's `needs` as they are.
- [X] T046 Validate the workflow with `actionlint .github/workflows/ci.yml` if available (otherwise
  `python3 -c 'import yaml,sys; yaml.safe_load(open(sys.argv[1]))' .github/workflows/ci.yml`). Then
  run the two compose jobs' commands locally for `previous` (quickstart §6). Record under *Notes*.

---

## Phase 9: Constitution and documentation (FR-018, FR-019)

- [X] T047 **Approval**: present the constitution amendment to the user and wait for approval
  (Governance: breaking changes need user approval; research R9). It covers:
  - Article I's new title and target;
  - the rewritten "OpenStack Version Targeting" section;
  - version 1.6.0 → 2.0.0 (MAJOR).
- [X] T048 `.specify/memory/constitution.md`, after T047:
  - Article I (`:81-87`): title "OpenStack API Compatibility (NON-NEGOTIABLE)", and the target "the two
    newest stable OpenStack releases, selected by `api_version`". Endpoints, Horizon and microversion
    ranges follow the selected release.
  - "OpenStack Version Targeting" (`:343-351`): the same target, and the per-service versions "in the
    version table, `internal/apiversion`". No release name or version value remains.
  - A new Sync Impact Report at the top, an Amendment Log entry `v2.0.0 — <date>`, and the footer
    version and *Last Amended*.

  `grep -n -i 'flamingo\|2025\.2' .specify/memory/constitution.md` returns only Amendment Log history.
- [X] T049 [P] `docs/CONFIGURATION.md`:
  - a section `api_version`: values, default, releases, the refusal message, the startup line, and that
    every node of a multi-node deployment uses the same value;
  - a `LIGHTSTACK_API_VERSION` row in the environment table (`:140`).
- [X] T050 [P] `README.md:24` and `:253`: "the two newest stable OpenStack releases (2026.2 Hibiscus and
  2026.1 Gazpacho), selected by `api_version`". The Horizon lines (`:189`, `:233`, `:255`) claim no
  verified image until Horizon is verified against the releases (branch review MD-3; spec Assumptions).
- [X] T051 [P] `charts/lightstack/CONTRACT.md:132`: API versions follow `apiVersion` (`actual` =
  Hibiscus, `previous` = Gazpacho). List `apiVersion` with the other values the contract names.
- [X] T052 [P] `docs/UPGRADING.md`, under `## v0.7.0`, add the section `### OpenStack release:
  api_version`:
  - Flamingo is no longer a target; `api_version` selects Hibiscus (default) or Gazpacho;
  - nothing to do for the default;
  - the chart value and the environment variable;
  - Block Storage's root version document now advertises `3.71`.
- [X] T053 `CLAUDE.md`: in "Core Philosophy" or "Project Overview", where the compatibility target is
  stated or implied, name the two newest stable releases selected by `api_version`. Check that the
  agent-context entry written at planning still matches the implementation.

---

## Phase 10: Polish and gates

- [X] T054 Gates on the final tree:
  - `make fmt`, `make lint`, `go vet ./...`;
  - `go test -p 1 ./... -count=1` on both backends;
  - `helm unittest charts/lightstack`;
  - contract tests and `./test/quick_test.sh` against the compose stack for `actual` and for
    `previous`.

  Record under *Notes*, separating old failures (T001) from new ones.
- [X] T055 Walk the spec's acceptance scenarios (US1–US5) and success criteria (SC-001–SC-007) and
  record, for each, the task and test that shows it.
- [X] T056 Update the `## Checklist` comment on cobaltcore-dev/cloud-storage#673 in place, ticking only
  what is done and verified. Preserve every existing tick.

---

## Dependencies

```text
T001 ─▶ T002 ─▶ T003 (approval) ─▶ T004, T005 ─▶ T006 ─▶ T007 ─▶ T008 ─▶ T009 ─▶ T010
T010 ─▶ Phase 3 (US1: T011, T012 ─▶ T013 ─▶ T014 ─▶ T015, T016 ─▶ T017)
T017 ─▶ Phase 4 (US2: T018–T024 ─▶ T025 ─▶ T026 ─▶ T027 ─▶ T028 ─▶ T029–T033 ─▶ T034)
T034 ─▶ Phase 5 (US3: T035 ─▶ T036)
T017 ─▶ Phase 6 (US4: T037, T038 ─▶ T039 ─▶ T040)        # beside Phase 4
T017 ─▶ Phase 7 (US5: T041; T042 after T034)
T034, T040 ─▶ Phase 8 (T043 ─▶ T044 ─▶ T045 ─▶ T046)
T047 (approval) ─▶ T048;  T049–T053 any time after T040
Everything ─▶ Phase 10 (T054 ─▶ T055 ─▶ T056)
```

- US2 needs US1's `release` resolution in `main.go` (T015).
- US3 needs US2's synthetic test (T018) for its dry run.
- US4 and US5 need only the config field (T014). The chart schema test (T038) needs the package
  (Phase 2).
- Within a phase: tests → recorded RED → implementation → GREEN.

## Parallel examples

- Phase 2: T004 and T005 (two test files).
- Phase 4: T018–T024 in parallel (seven test files). After T026–T028, T029–T033 in parallel (five
  production files in five packages).
- Phase 6 beside Phase 4: T037 and T038 touch only the chart and `internal/apiversion`.
- Phase 9: T049–T052 in parallel (four docs).

## Implementation strategy

1. **MVP = Phases 1–3 (US1)**: the setting exists, is validated and logged. Nothing a client sees has
   changed yet.
2. **Phase 4 (US2)**: the read path. This is the bulk of the change and what the service tickets
   need.
3. **Phases 5–7**: the table's editability, the chart, the same-database check.
4. **Phase 8**: CI runs both values.
5. **Phase 9**: the constitution (after approval) and docs.
6. **Phase 10**: gates and the ticket.

Commit boundaries follow the phases. The user commits; nothing in this list commits.

## Notes

*(Baseline failures, captured documents, RED and GREEN records.)*

- **Entry naming changed (2026-12-14, user request)**: `table.go`'s entries are now `actual` and
  `previous`, and the mapping line `var actual, previous = hibiscus, gazpacho` is gone. Adopting a
  newer release swaps the two names and writes the new release into `actual`. Spec FR-006 and US3
  scenario 3, research R3, data-model and plan updated; the T036 note below describes the dry run as
  it was done, on `hibiscus`, which is now `actual`. `go test ./internal/apiversion/...` green.

- **T054 gates (2026-12-14, before the constitution edit)**: `gofmt` clean on every changed file;
  `make lint` 0 issues; `go vet ./...` clean; `go test -p 1 -count=1` over CI's package list: 23
  packages ok on PostgreSQL and 23 on SQLite (baseline 21 + `apiversion` + `placement`);
  `helm unittest charts/lightstack` 198/198 and `charts/lightstack/ci/run-tests.sh` OK. Whole
  contract suite and `test/quick_test.sh` against the branch binary on a fresh SQLite stack, as the
  CI SQLite job runs it, once per value: `actual` and `previous` both contract exit 0 (6 packages
  ok) and quick 17 passed / 0 failed; the startup line named each value's release. A first per-value
  run had set Glance and Block Storage to `stub` storage and failed
  `TestGlanceDownloadImageData_Contract` under both values (the stub store returns zeroed bytes);
  with the configuration's `local` storage, as CI uses, it passes. The compose (PostgreSQL) jobs
  were not run locally.

- **T034 GREEN (2026-12-14)**: PostgreSQL full suite (`go list ./... | grep -v /test/contract`, `-p 1`)
  exit 0, 23 packages ok. The SQLite pass of the same run failed to build five packages
  (`undefined: apiversiontest.ComputeVersion`, …): the shared expected-document builders were added to
  `apiversiontest` while that pass was compiling. Re-run on SQLite of every package touched
  (`cmd/...`, `apiversion`, `cinder`, `common`, `glance`, `keystone`, `neutron`, `nova`, `placement`):
  all ok. T054 re-runs both backends whole.
- **Shared expected documents (2026-12-14)**: `apiversiontest/documents.go` holds the expected shape of
  every version document (`ComputeVersion`, `BlockStorageVersion`, `IdentityRoot`, …); the seven
  service tests and the contract test use them, so each shape is written once.
- **T035 RED / T036 GREEN (2026-12-14)**: `TestSelectReturnsACopy` failed for **both** names: changing
  the `actual` entry's extension and image slices changed `previous` too (shared backing arrays).
  `Select` now returns `clone()` (`slices.Clone` of both slices); green. SC-004 dry run with
  `go run -overlay` (worktree untouched): `table.go` gives `hibiscus` its own Compute value with
  maximum `2.104`; Compute's `GET /v2.1` then serves `"version":"2.104"` and header `compute 2.104`
  for `actual`, `"2.90"` and `compute 2.90` for `previous`. The diff is that one entry in `table.go`.
- **T038 (2026-12-14)**: written after T040 (the Go suite was running when the chart changed), so it
  passed on first run. Shown to catch drift on a copy of the tree (`rsync` to `/tmp`, enum extended
  with `older`): fails naming `[actual previous older]` against `Names()`.
- **T041 (2026-12-14)**: `TestAPIVersionSwitchKeepsDatabase` passes on first run, as expected: the
  setting is not stored, so there is no RED to see (FR-014 holds by construction). It migrates a
  SQLite database under `actual`, runs `lightstack-migrate up` again under `previous`, and asserts
  `Database is already up to date` and an unchanged `applied_migrations` count.
- **T042 (2026-12-14)**, by hand, stub binary on one SQLite file, standard ports: under `actual`
  created network `t042-net` and volume `t042-vol`; restarted with `LIGHTSTACK_API_VERSION=previous`
  (log: `API version: previous (OpenStack 2026.1 Gazpacho)`, `Database is already up to date`), both
  listed; restarted with `actual`, both listed, again `already up to date`.
- **T043 (2026-12-14)**: against the base binary (`fb73774`) the contract test fails on
  `Block Storage /` only (`3.70`); against this branch it passes under `actual` and, with the stack
  restarted under `previous`, under `previous`.
- **T044–T046 (2026-12-14)**: compose passes `LIGHTSTACK_API_VERSION` through and now publishes
  Placement's `8778`, which the contract test reads (the compose stack published no Placement port
  before). `ci.yml`: matrix on the three jobs, job-level `LIGHTSTACK_API_VERSION`, names and the SQLite
  artifact carry the value, a step greps the startup line. Parsed with PyYAML: the three jobs carry
  the matrix and the variable; `status-check.needs` unchanged. `actionlint` is not installed, and
  fetching it with `go run …@latest` was refused by the session's permission check, so it was not
  run. In its place the jobs' commands ran locally for both values against the binary (as the SQLite
  job does): `test/quick_test.sh` 17 passed / 0 failed under `previous` and under `actual`.

- **T028–T033 (2026-12-14)**: every version document reads `svc.release`; `GET /` of Identity reads
  `release` in `createKeystoneServer`. FR-012 grep (T034's command) over production code outside
  `internal/apiversion` returns only two comment lines in `internal/nova/microversion.go` (the
  "2.90"/"2.9" explanation of finding A6); no version-document value remains.
- **T037/T039 RED, T040 GREEN (2026-12-14)**: before T040, `helm unittest` failed the two render cases
  (no `api_version`; `apiVersion` an unknown property) and the `extraEnv` case. The schema refusal
  of `apiVersion: bogus` lives in `tests/schema_test.yaml` with that suite's convention
  (`errorPattern: "apiVersion|must be one of|schema"`, template `service.yaml`; helm-unittest reports
  a schema failure under `secret.yaml` as an error, not a failed template), plus
  `ci/invalid-values/bad-apiversion.yaml` for the bash gate. That case also passed before T040,
  because the schema then refused the key as unknown; its reason changed (enum), not its result.
  After T040: `helm unittest charts/lightstack` 198/198, `charts/lightstack/ci/run-tests.sh` OK
  (`ok (rejected): bad-apiversion.yaml`, key coverage 32). A first attempt rewrote
  `values.schema.json` through `json.dumps` (441 lines reformatted); restored and inserted by text
  (6 lines).
- **T049–T053 (2026-12-14)**: `docs/CONFIGURATION.md` (section "OpenStack Release" + TOC +
  environment row), `README.md` (`:24`, `:253-254`), `charts/lightstack/CONTRACT.md` (inputs +
  endpoints), `docs/UPGRADING.md` (v0.7.0 section), `CLAUDE.md` (Core Philosophy).

- **T018–T024 design (2026-12-14)**: every service's version test registers the version handlers
  directly on a gin engine with a nil database (no constructor touches it), so they need no
  database or auth. A shared helper, `apiversiontest.AssertDocument`, compares a document with every
  `links` key removed (links follow the request host, not the table); Network's test checks
  `links: []` separately. Expected documents are today's shape (T001) with the entry's fields
  substituted, and `apiversion`'s `TestSelect` holds both entries to today's values, so together
  they pin "unchanged". `apiversiontest.Entries` and `apiversiontest.Actual` serve every package.
- **T025 RED (2026-12-14)**: step one, all seven packages fail to build (`too many arguments in call to
  NewService`). Step two, after T026–T027: `actual` and `previous` pass everywhere except Block
  Storage's root (`got "version":"3.70" want "3.71"`), and every `synthetic` case fails (Identity
  ×2, Network, Block Storage, Image, Placement). Compute still fails to build
  (`microversionMiddleware undefined`) until T028.
- **T027 (2026-12-14)**: 76 call sites now pass `testRelease` (`grep -rnE 'NewService\([^,]+,
  testRelease,'` → 76). The regex also matched 5 calls of `internal/metadata`'s own `NewService`,
  which this feature does not change; reverted, `git diff internal/metadata` empty. `testRelease`
  is defined once per package in `release_test.go` (nova, cinder, glance, keystone, neutron,
  cmd/lightstack).

- **T017 GREEN (2026-12-14)**: `go test -p 1 -count=1 ./internal/common/ ./cmd/lightstack/` ok
  (PostgreSQL). `TestStartupRefusals/unknown_api_version` and `unknown_LIGHTSTACK_API_VERSION` pass for
  all four entry points, `lightstack-migrate` included, so the hand-run of `lightstack-migrate` the
  task names is covered by the test. `TestStartupLogsAPIVersion` passes for default, file and
  environment.

- **T010 GREEN (2026-12-14)**: `go vet ./...` clean; `go test -p 1 -count=1 ./internal/apiversion/...
  ./internal/nova/` ok on PostgreSQL and SQLite. Nova's gate variables are now keyed literals
  (`microversion{Major: 2, Minor: 21}`): vet's composites check flags unkeyed literals of a type from
  another package, which the alias makes them.
- **T013 RED (2026-12-14)**: `internal/common` does not build (`cfg.APIVersion undefined`).
  `TestStartupRefusals/unknown_*`: every entry point accepts the value (server and migrate exit 0,
  cleanup 0, console-tokens fails later on the missing database). `TestStartupLogsAPIVersion`: the
  server stops at `failed to ping database` without the line.

- **T006 RED (2026-12-14)**: `go test ./internal/apiversion/` → `[setup failed]`: package
  `internal/apiversion/apiversiontest` does not exist, and the types `Release`, `Version`,
  `Microversion`, … are undefined. T005 moved no case out of `internal/nova/microversion_test.go`:
  that file tests ordering only through the gates, which T019 adapts. The type's own ordering and
  parse cases are new in `internal/apiversion/microversion_test.go`.

- **T001 baseline (2026-12-14, `fb73774`)**: `go test -p 1 -count=1 $(go list ./... | grep -v /test/contract)`
  green on PostgreSQL (`make db-up`) and on SQLite: 21 packages `ok`, 3 without test files, no
  failure on either. `helm unittest charts/lightstack`: 25 suites, 194 tests passed. No pre-existing
  failure to tell apart later.

- **T001 documents (2026-12-14, `fb73774`, stub mode, SQLite, ports shifted: Identity 45357, Compute
  18774, Network 19696, Block Storage 18776, Image 19292; Placement fixed at 8778).** Links depend on
  the request host and port, not on the table; tests compare the table fields and keep each link's
  shape. `HEAD /v2.1` answers `405` (GET only), so the headers were read with GET.

```text
== :45357/
{"versions":{"values":[{"id":"v3.14","links":[{"href":"http://localhost:45357/v3","rel":"self"}],"status":"stable"}]}}
== :45357/v3
{"version":{"id":"v3.14","links":[{"href":"http://localhost:35357/v3","rel":"self"}],"media-types":[{"base":"application/json","type":"application/vnd.openstack.identity-v3+json"}],"status":"stable"}}
== :18774/
{"versions":[{"id":"v2.1","links":[{"href":"http://localhost:8774/v2.1","rel":"self"}],"min_version":"2.1","status":"CURRENT","version":"2.90"}]}
== :18774/v2.1
{"version":{"id":"v2.1","links":[{"href":"http://localhost:8774/v2.1","rel":"self"}],"min_version":"2.1","status":"CURRENT","version":"2.90"}}
== :19696/
{"versions":[{"id":"v2.0","links":[{"href":"http://localhost:9696/v2.0","rel":"self"}],"status":"CURRENT"}]}
== :19696/v2.0
{"version":{"id":"v2.0","links":[{"href":"http://localhost:9696/v2.0","rel":"self"}],"status":"CURRENT"}}
== :18776/
{"versions":[{"id":"v3.0","links":[{"href":"http://localhost:8776/v3/","rel":"self"}],"media-types":[{"base":"application/json","type":"application/vnd.openstack.volume+json;version=3"}],"min_version":"3.0","status":"CURRENT","updated":"2021-04-07T00:00:00Z","version":"3.70"}]}
== :18776/v3
{"version":{"id":"v3.0","links":[{"href":"http://localhost:8776/v3/","rel":"self"}],"media-types":[{"base":"application/json","type":"application/vnd.openstack.volume+json;version=3"}],"min_version":"3.0","status":"CURRENT","updated":"2021-04-07T00:00:00Z","version":"3.71"}}
== :19292/
{"versions":[{"id":"v2.9","links":[{"href":"http://localhost:9292/v2/","rel":"self"}],"status":"CURRENT"}]}
== :19292/v2
{"version":{"id":"v2.9","links":[{"href":"http://localhost:9292/v2/","rel":"self"}],"status":"CURRENT"}}
== :8778/
{"versions":[{"id":"v1.0","links":[{"href":"http://localhost:8778/","rel":"self"}],"max_version":"1.40","min_version":"1.0","status":"CURRENT"}]}
== :8778/v1
{"unauthorized":{"code":401,"message":"authentication required"}}
== :8778/v1 (token)
{"version":{"id":"v1.0","links":[{"href":"http://localhost:8778/","rel":"self"}],"max_version":"1.40","min_version":"1.0","status":"CURRENT"}}
== :19696/v2.0/extensions
{"extensions":[{"alias":"security-group","description":"The security groups extension","links":[],"name":"security-group","updated":"2012-10-05T10:00:00-00:00"},{"alias":"stateful-security-group","description":"Indicates if the security group is stateful or not","links":[],"name":"Stateful security group","updated":"2019-11-26T09:00:00-00:00"},{"alias":"router","description":"Router abstraction for basic L3 forwarding","links":[],"name":"Neutron L3 Router","updated":"2012-07-20T10:00:00-00:00"},{"alias":"port-security","description":"Port security extension","links":[],"name":"Port Security","updated":"2012-07-23T10:00:00-00:00"},{"alias":"binding","description":"Expose port bindings of a virtual port to external application","links":[],"name":"Port Binding","updated":"2014-02-03T10:00:00-00:00"},{"alias":"provider","description":"Provider network extension","links":[],"name":"Provider Network","updated":"2012-09-07T10:00:00-00:00"},{"alias":"quotas","description":"Expose resource quotas","links":[],"name":"Quota management support","updated":"2012-07-29T10:00:00-00:00"},{"alias":"dhcp_agent_scheduler","description":"Schedule networks among dhcp agents","links":[],"name":"DHCP Agent Scheduler","updated":"2013-02-07T10:00:00-00:00"},{"alias":"quota_details","description":"Expose functions for quotas usage statistics per project","links":[],"name":"Quota details management support","updated":"2017-02-10T10:00:00-00:00"}]}
== headers GET :18774/v2.1
== headers GET :18774/v2.1/flavors (no version)
HTTP/1.1 200 OK
Openstack-Api-Minimum-Version: compute 2.1
Openstack-Api-Version: compute 2.90
== 406 at 2.91
HTTP/1.1 406 Not Acceptable
Content-Type: application/json; charset=utf-8
Openstack-Api-Minimum-Version: compute 2.1
Openstack-Api-Version: compute 2.90
Date: Mon, 14 Dec 2026 12:01:49 GMT
Content-Length: 119

{"computeFault":{"code":406,"message":"Version 2.91 is not supported by the API. Minimum is 2.1 and maximum is 2.90."}}
== headers GET :18774/v2.1 (GET)
HTTP/1.1 200 OK
Openstack-Api-Minimum-Version: compute 2.1
Openstack-Api-Version: compute 2.90
```

- **Branch review fixes (2026-12-15)**: the review report's findings, all fixed. Compute's middleware
  parses the header once (SRC-1; `resolveMicroversion`, `negotiatedVersionOutOfRange` and
  `appliedMicroversion` gone). `LoadConfig` keeps the selected entry in `cfg.Release`, so `main.go` and
  teardown no longer select it again (SRC-2). `ExtensionsOf` copies the alias it is keyed by into
  `Alias`, and panics on an alias without text, now tested (SRC-3, SRC-4). Every helm-unittest
  `errorPattern` is Helm's exact text; the loose `X|…|schema` alternations had hidden two stale
  expectations (HELM-1 and its nine siblings). Constitution 2.0.0 applied on approval (MD-1, T047).
  `CONFIGURATION.md` names every command the refusal stops (MD-2). README, `HORIZON_SETUP.md`,
  `UNIFIED_DEPLOYMENT.md`, both `local_settings` and `run_contract_tests.sh` no longer call Flamingo the
  target, and no longer claim Lightstack is verified with Flamingo (MD-3). CI's compose jobs check the
  startup line, and the contract job waits for Placement too (OTHER-1); the compose port comment is
  corrected (OTHER-2). `test/rbd_lifecycle_live.sh` joins the cluster's network namespace under podman
  as well: podman-compose's pod shares nothing, so the runner joins the pod and the container.

- **T054 gates (2026-12-15, final tree)**: `gofmt` clean on every changed file, `go vet ./...` and
  `test/contract` clean, `make lint` 0 issues, FR-012 grep empty. `ci-local --full`: build, lint,
  migrations, script and harness tests, govulncheck, unit tests on SQLite and PostgreSQL (whole),
  Helm charts (198/198), sign-off, release image + SBOM + scan, and every stack job pass — contract
  and quick + Horizon probe on the PostgreSQL compose stack, CLI conformance on PostgreSQL, and
  contract + quick, Horizon probe and CLI conformance on SQLite once for `actual` and once for
  `previous`. Native Ceph skipped (no librados headers on the host; the RGW job builds it). RGW:
  the run failed `TestRBDLifecycleLive` (the runner could not reach the monitor; fixed in
  `test/rbd_lifecycle_live.sh`, see above), and its Glance, tenant S3 and Swift scripts passed; a
  rerun of the RGW stack with the fixed script passed `TestRBDLifecycleLive`. No new failures against T001's baseline.

- **T055 acceptance walk (2026-12-15)**:
  - US1 / SC-001 — T011–T017: `TestLoadConfigAPIVersion` (`cfg.Release` included),
    `TestStartupLogsAPIVersion`, `TestStartupRefusals`; ci-local's native jobs and CI grep the
    startup line per value.
  - US2 / SC-002 — T018–T034: `TestComputeVersionDocuments`, `TestBlockStorageVersionDocuments`,
    `TestImageVersionDocuments`, `TestNetworkVersionDocuments`, `TestPlacementVersionDocuments`,
    `TestIdentityVersionDocument`, `TestIdentityRootDocument`, the microversion tests (headers, `406`,
    gates), and the contract test `TestVersionDocumentsServeTheSelectedRelease` for both values.
  - SC-003 — the FR-012 grep over `internal` and `cmd` outside `internal/apiversion`: empty.
  - US3 / SC-004 — T035–T036: `TestSelect`, `TestEntryInvariants`, `TestSyntheticDiffersEverywhere`,
    `TestSelectReturnsACopy`, `TestExtensionsOfRefusesAnAliasWithoutText`; the T036 dry run touched
    `table.go` only.
  - US4 / SC-007 — T037–T040: helm-unittest config-render, extra-env and schema cases,
    `ci/invalid-values/bad-apiversion.yaml` (`run-tests.sh` OK), `TestChartSchemaNamesTheSettingsValues`.
  - US5 / SC-005 — T041–T042: `TestAPIVersionSwitchKeepsDatabase` and the T042 run by hand.
  - SC-006 — T054 above.

# Research: `api_version` — select the actual or previous OpenStack release

**Feature**: SPEC-036 (cobaltcore-dev/cloud-storage#673) | **Date**: 2026-12-14

Every decision below was taken against the code on `feature/673` (base `fb73774`). Counts come from
commands, quoted where they matter.

## Inventory: where versions live today

| Service | Document(s) | Values | Source |
|---|---|---|---|
| Identity | `GET /` (root), `GET /v3` | `v3.14`, `stable` | `cmd/lightstack/main.go:818-830` (a closure), `internal/keystone/handlers.go:176-190` |
| Compute | `GET /`, `GET /v2.1`, every `/v2.1/*` response header, the `406` | `v2.1`, `CURRENT`, `2.1`–`2.90` | `internal/nova/handlers.go:58-61` (`novaMinVersion`, `novaCurrentVersion`), `:514`, `:538`; `internal/nova/microversion.go:117`, `:176-209` |
| Network | `GET /`, `GET /v2.0`, `GET /v2.0/extensions` | `v2.0`, `CURRENT`, 9 extensions | `internal/neutron/network.go:337`, `:355`, `:370` |
| Block Storage | `GET /`, `GET /v3` | `v3.0`, `CURRENT`, `3.0`–`3.70` (root) / `3.71` (`/v3`), `updated` `2021-04-07T00:00:00Z` | `internal/cinder/volumes.go:3068`, `:3098` |
| Image | `GET /`, `GET /v2` | one entry: `v2.9`, `CURRENT` | `internal/glance/images.go:172`, `:193` |
| Placement | `GET /`, `GET /v1` | `v1.0`, `CURRENT`, `1.0`–`1.40` | `internal/placement/placement.go:13-16`, `:39`, `:62` |

Only Compute negotiates: `grep -rn 'OpenStack-API-Version' internal --include='*.go'` hits only
`internal/nova/` and the CORS header list. Block Storage's own extension list
(`internal/cinder/volumes.go:2941`) is not a version value (spec Assumptions).

## R1 — Where the table lives

**Decision**: A new leaf package, `internal/apiversion`. Go values, no file read at runtime, no
imports of other internal packages, so `internal/common`, every service and `cmd/` can import it
without a cycle.

**Rationale**: The ticket wants "a table in code". The compiler then checks its shape, and a typo in a
field name fails the build instead of a request. A package of its own keeps the table, its types and
its tests in one place that each service ticket edits.

**Alternatives considered**:
- *`internal/common`*: works, but `common` is already config, errors, auth helpers and URLs; the
  table would be one more unrelated thing in it, and its tests would run with all of `common`'s.
- *An embedded YAML/JSON file*: a second format to parse and validate at startup, and a new failure
  mode (a malformed file) that a Go literal cannot have.

## R2 — Shape of an entry

**Decision**:

```go
type Microversion struct{ Major, Minor int }  // moved from internal/nova (R6)

type Version struct {
    ID      string        // "v2.1", "v3.14"
    Status  string        // "CURRENT", "SUPPORTED", "stable"
    Min     Microversion  // zero where the service has no range
    Max     Microversion
    Updated string        // "" where the document carries none
}

type Network struct {
    Version
    Extensions []string   // aliases, in the order GET /v2.0/extensions lists them
}

type Release struct {
    Name         string    // "2026.2 Hibiscus"
    Identity     Version
    Compute      Version
    Network      Network
    BlockStorage Version
    Image        []Version // the version list, newest first
    Placement    Version
}
```

Each Network extension's fixed text lives once beside the table, keyed by alias:
`var extensionText = map[string]Extension{...}` with `Extension{Alias, Name, Description, Updated}`.
`ExtensionsOf(aliases []string) []Extension` returns them in the given order.

**Rationale**: FR-005 (clarification 2): an entry holds every field that can differ between releases.
The handlers keep the shape of their documents (which keys appear, links, media types), so a field
a document never carried today, such as Compute's `updated`, stays absent. Service names follow
OpenStack's service types, as the catalog does.

**Alternatives considered**: a per-service interface or map of documents — more indirection for six
fixed services; whole documents per release (rejected in clarification 2).

## R3 — Writing shared values once, and naming the entries

**Decision**: Each value both releases share is a package-level variable that both entries reference;
only differing values are written inside an entry. Today every value is shared:

```go
var identity = Version{ID: "v3.14", Status: "stable"}
// …
var actual = Release{Name: "2026.2 Hibiscus", Identity: identity, Compute: compute, …}
var previous = Release{Name: "2026.1 Gazpacho", Identity: identity, Compute: compute, …}
```

`Select(name string) (Release, error)` maps `actual`/`previous` (and `""` → `actual`) to an entry.
`Names()` returns `["actual", "previous"]`; the error text is built from it, so the accepted values are
spelled in one place.

**Rationale**: FR-006, FR-007, SC-004. A service ticket that raises Compute's maximum for Hibiscus only
replaces `Compute: compute` in `actual` with its own value; `previous` is untouched. Adopting a newer
release renames `actual` to `previous` and `previous` to `actual`, and writes the new release's name
and values into the new `actual`.

**Alternatives considered**:
- *Entries named after their release (`hibiscus`, `gazpacho`) plus a mapping line
  `var actual, previous = hibiscus, gazpacho`* — the first design. It keeps a release's values under
  one name across releases, but needs the extra line. Changed during implementation at the user's
  request (spec Clarifications).
- *A map from name to entry* — more indirection for two fixed entries.

## R4 — The setting, its override and validation

**Decision**: `common.Config` gains `APIVersion string \`yaml:"api_version"\``. In `LoadConfig`, after
the file: `LIGHTSTACK_API_VERSION`, when non-empty, replaces it (beside the other overrides,
`internal/common/config.go:294-335`); an empty result becomes `actual`; then
`apiversion.Select(cfg.APIVersion)` validates it, and an error is returned as
`api_version "Actual" is not valid; accepted values: actual, previous` (the wording of the existing refusals, `cmd/lightstack/startup_refusal_test.go:159`). Validation happens before
`loadConfig` (`cmd/lightstack/main.go:527`) returns, so every entry point refuses it before anything
listens. `lightstack-migrate` (`cmd/lightstack-migrate/main.go:41`) loads the same config and refuses it
too — the same file serves both, and a bad value should fail whichever reads it first.

`LoadConfig` keeps the selected entry in `cfg.Release` (`yaml:"-"`), so no caller selects again and
none carries an error branch that cannot be reached (branch review SRC-2).

**Rationale**: FR-001–FR-003, FR-001a. The value is normalised once, so every reader sees `actual`
or `previous`, never `""`.

**Alternatives considered**: storing the resolved `Release` in an unexported `Config` field — a config
built as a literal in a test would carry a zero entry silently.

## R5 — How services receive the entry

**Decision**: Each constructor takes `release apiversion.Release` as its second parameter, after the
database: `nova.NewService(pool, release, …)`, `cinder.NewService(pool, release, …)`,
`glance.NewService(pool, release, …)`, `keystone.NewService(pool, release, authService)`,
`neutron.NewService(pool, release, …)`, `placement.NewService(release)`. The service stores it as
`svc.release`. `internal/teardown/teardown.go:114` passes the entry it resolves from its `cfg`.

Call sites (counted with `grep -rnF '<pkg>.NewService(' --include='*.go'` plus in-package
`[^.a-zA-Z]NewService(`): production 7 (`cmd/lightstack/main.go` 6, `internal/teardown/teardown.go` 1);
tests 76 (nova 22, cinder 17, glance 3, keystone 12, neutron 22, placement 0). Tests pass a package-level `testRelease` (the `actual` entry) or a synthetic one.

**Rationale**: FR-008 — "the same way it receives the database" (ADR-001). The whole entry is passed,
not just the service's slice of it, because the service tickets gate behaviour per release (e.g. #674's
Hibiscus-only cascade revocation, #677's reader enforcement) and will add fields to the entry for it.

**Alternatives considered**: a setter (`svc.SetRelease`) — a forgotten call leaves a zero entry
serving empty documents; a process-wide handle — forbidden by ADR-001.

## R6 — Compute negotiation reads the selected range

**Decision**:
1. Nova's private `microversion` type moves to `apiversion.Microversion` (with `AtLeast`, `String`,
   `ParseMicroversion`), because the table's ranges are typed with it. Nova keeps
   `type microversion = apiversion.Microversion` so its gate variables (`microversion{2, 21}`, …) and
   their call sites stay as they are.
2. `MicroversionMiddleware()` becomes `svc.microversionMiddleware()`. It reads
   `svc.release.Compute.Min`/`.Max` for the range check, the `406` message and both headers. It resolves
   the requested microversion **once** — absent, `latest` or unparseable → the selected maximum, as
   today (register entries 1 and 2) — and stores it in the request context.
3. `requestedMicroversion(c)` reads the stored value. Without one (a handler reached outside the
   middleware — only possible in a test) it returns the zero microversion, so every gate is closed:
   no negotiation means no gated behaviour, never more than was asked for.
4. `ListVersions` and `GetVersion` (`internal/nova/handlers.go:514`, `:538`) render
   `svc.release.Compute`.

The five gate call sites (`diagnostics.go:85`, `advanced_actions.go:1284`, `handlers.go:3945`,
`tenant_usage.go:137`, `:152`, `:181`) are unchanged: they call `requestedMicroversion(c)`.

**Rationale**: FR-010. Resolving once per request also removes the repeated parse of a constant.
The zero fallback replaces today's `microversionDeletedInstanceActions` fallback
(`microversion.go:118-120`), which existed only because parsing a constant could fail.

**Alternatives considered**: making every gate a method on `*Service` — the three
`tenant_usage.go` helpers are free functions taking a `*gin.Context`, and they would all need the
service threaded through for a value the context already carries per request.

## R7 — Identity's root document

**Decision**: The closure at `cmd/lightstack/main.go:818` reads `release.Identity` instead of the
literal; it stays a closure. Its hard-coded `http://localhost:%d` link is today's inconsistency and
stays (spec Assumptions).

**Rationale**: Moving it into `keystone.Service` would mean giving the service its port to keep the
link unchanged — change for no gain in this feature.

## R8 — Proving the documents unchanged and table-driven

**Decision**: Three kinds of tests.

1. **Characterisation, per service** (`internal/<svc>/version_documents_test.go`): each document as a
   JSON literal of what is served today, compared for both names. Written first against today's
   constructors, they pass (they pin today) — except Block Storage's root, which asserts `3.71` and
   fails: RED for FR-011.
2. **Table-driven, per service**: the service built with a **synthetic** entry whose every value
   differs from today's (e.g. Compute `2.1`–`2.50`, Image `v9.9` `SUPPORTED`, Network aliases
   `["router"]`). The documents, Compute's headers and its `406` must show the synthetic values. This is
   the mechanical form of FR-012/SC-003: a constant left in a handler fails it. RED until R5/R6 land.
3. **Table invariants** (`internal/apiversion/apiversion_test.go`): `Select` for `""`, both names,
   `Actual`, `bogus` (message names both); every entry's `Min ≤ Max` where a range exists; every
   Network alias in every entry has text; Block Storage's maximum is the one value both documents read;
   `Names()` equals the chart schema's enum (R11).

Plus `LoadConfig` cases in `internal/common/config_test.go` and a startup refusal in
`cmd/lightstack/startup_refusal_test.go` (which builds and runs the binary): `api_version: bogus` exits
non-zero naming both values; no setting logs `actual` and `2026.2 Hibiscus`.

A contract test, `test/contract/version_table_test.go` (same module, so it may import
`internal/apiversion`), reads every live document and compares it with
`apiversion.Select(os.Getenv("LIGHTSTACK_API_VERSION"))`. Run per value in CI (R10), it is FR-017's
check that the deployed binary serves the selected entry; the existing
`test/contract/nova/version_document_test.go` keeps checking shape.

## R9 — The constitution amendment

**Decision**: Version `1.6.0 → 2.0.0` (MAJOR).
- Article I is renamed "OpenStack API Compatibility (NON-NEGOTIABLE)"; its target is "the two newest
  stable OpenStack releases, selected by `api_version`"; "Flamingo specifications", "Horizon (Flamingo
  version)" and "Flamingo microversion ranges" become the selected release's.
- "Technology Constraints → OpenStack Version Targeting" (`:343-351`) states the same target and points
  to `internal/apiversion` for every per-service version; its release name and ranges go.
- A Sync Impact Report and an Amendment Log entry record it.

**Rationale**: Changing a NON-NEGOTIABLE article's target is a redefinition, not an addition: something
compliant with Flamingo is not thereby compliant with Hibiscus. That is MAJOR in the constitution's
semantic versioning. The Governance section requires **user approval for breaking changes** and a
migration plan for deployments; the migration plan is `docs/UPGRADING.md` (FR-019), and the approval is
the maintainer's, asked for at review.

**Alternatives considered**: MINOR (1.7.0) — the amendment log uses MINOR for added exceptions; this
replaces the principle's subject.

## R10 — CI once per value

**Decision**: `strategy.matrix.api_version: [actual, previous]` on the three jobs that run the contract
tests or the quick suite: `contract-tests` (compose, PostgreSQL), `contract-tests-sqlite` (binary,
SQLite) and `integration-tests` (compose, `test/quick_test.sh`). Each sets
`LIGHTSTACK_API_VERSION: ${{ matrix.api_version }}`. `deployments/docker-compose.yml` passes it through
(`LIGHTSTACK_API_VERSION: "${LIGHTSTACK_API_VERSION:-}"`; empty = no override). The SQLite job, which
already keeps the server's log, gains one step asserting the startup line names the value and its
release. Artifact names gain the matrix value so the two runs do not collide. The summary job's `needs`
keep the job ids; a matrix job's result is the aggregate.

**Rationale**: FR-017, SC-006, and the clarification that CI selects the value with the environment
variable.

## R11 — Chart

**Decision**: Top-level `apiVersion: actual` in `values.yaml`; `values.schema.json` gains
`"apiVersion": {"type": "string", "enum": ["actual", "previous"], "default": "actual"}` (the schema
refuses unknown top-level keys, `additionalProperties: false`); the shared pod template sets
`LIGHTSTACK_API_VERSION: {{ .Values.apiVersion | quote }}`. An environment variable rather than a
config key, because with `secrets.existingSecret` the chart renders no configuration: a config key
would be ignored there and its change would roll nothing, where the variable reaches the pods, overrides
the operator's file and, being part of the pod template, rolls them. The `extraEnv` guard at
`_helpers.tpl:117` refuses `LIGHTSTACK_API_VERSION` beside the database variables, with its own message.
helm-unittest: `api_version_env_test.yaml` (Deployment and DaemonSet, with and without
`secrets.existingSecret`, both values), `config_render_test.yaml` (no `api_version` in the config), a
schema failure for `bogus`, and `extra_env_reserved_test.yaml` (the refused variable). The Go test in R8 keeps the schema's enum equal to
`apiversion.Names()`.

## R12 — Documentation

- `docs/CONFIGURATION.md`: `api_version` (values, default, releases, every node the same value) and
  `LIGHTSTACK_API_VERSION` in the environment table (`:140`).
- `README.md:24`, `:253`: the two newest stable releases, selected by `api_version`. Lines about the
  Horizon image (`:189`, `:233`, `:255`) are verification work (spec Assumptions).
- `charts/lightstack/CONTRACT.md:132`: API versions follow `apiVersion`; the value listed with the others.
- `docs/UPGRADING.md`, under `## v0.7.0`: Flamingo is no longer a target; `api_version` and its default;
  Block Storage's root document now advertises `3.71`.
- `CLAUDE.md`: the agent-context entry (generated) and the "Project Overview" line naming the target.

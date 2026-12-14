# Feature Specification: `api_version` — select the actual or previous OpenStack release

**Feature Branch**: `feature/673`
**Created**: 2026-12-14
**Status**: Implemented (2026-12-15)
**Input**: GitHub issue cobaltcore-dev/cloud-storage#673, "[FEAT] - lightstack - api_version: select actual or previous OpenStack release" (part of epic #672)

## Context

Every service writes its advertised API versions into its own handlers today. Nothing ties those
values to an OpenStack release, so they drift apart. Epic #672 has Lightstack serve either of the two
newest stable OpenStack releases. This feature builds the mechanism only: one setting that picks the
release, and one per-release version table that every service reads its advertised versions from.
Each service's own values and behaviour change in that service's child ticket of the epic, not here.

| `api_version` | OpenStack release (as of 2026-12-13) |
|---|---|
| `actual` (default) | 2026.2 Hibiscus |
| `previous` | 2026.1 Gazpacho |

## User Scenarios & Testing *(mandatory)*

### User Story 1 - The operator picks the release (Priority: P1)

An operator running Lightstack decides which OpenStack release it presents to clients: the newest
(`actual`) or the one before it (`previous`). They write one setting, or leave it out. Lightstack
tells them at startup which release it resolved to, and refuses to start on a value it does not know.

**Why this priority**: Without the setting there is nothing to select. Everything else reads it.

**Independent Test**: Start Lightstack three times — without the setting, with `previous`, with a
made-up value — and read the startup output.

**Acceptance Scenarios**:

1. **Given** a configuration without `api_version`, **When** Lightstack starts, **Then** it serves
   `actual` and logs `actual` together with `2026.2 Hibiscus`.
2. **Given** `api_version: previous`, **When** Lightstack starts, **Then** it logs `previous` together
   with `2026.1 Gazpacho`.
3. **Given** `api_version: anything-else`, **When** Lightstack starts, **Then** startup fails before
   any service listens, and the message names both accepted values, `actual` and `previous`.

---

### User Story 2 - Clients see versions from one table, unchanged (Priority: P1)

An OpenStack client (CLI, SDK, Terraform provider, Horizon) discovers each service's versions and
negotiates a microversion. Every version document it reads, every version header it receives and
every out-of-range refusal it gets comes from the selected release's entry in the table. In this
feature both entries hold the values Lightstack advertises today, so no client sees a difference.

**Why this priority**: This is the read path the service tickets build on. It must exist, and it must
not move anything clients depend on.

**Independent Test**: Capture every version document and the Compute version headers before the
change; after it, compare them for `actual` and for `previous`.

**Acceptance Scenarios**:

1. **Given** either value, **When** a client reads any service's version documents, **Then** they
   equal today's documents, except Block Storage's root maximum, which becomes `3.71` (FR-011).
2. **Given** either value, **When** a client sends a Compute request with a microversion inside the
   advertised range, **Then** the response's version headers report the applied version and the
   minimum, from the table.
3. **Given** either value, **When** a client asks Compute for a microversion outside the advertised
   range, **Then** it is refused with `406` naming the minimum and maximum from the table.
4. **Given** the source after this feature, **When** a reviewer searches the service handlers,
   **Then** none holds an advertised version value of its own.

---

### User Story 3 - A service ticket changes its values in one place (Priority: P2)

A developer working on a service child of the epic (Identity, Compute, Network, Block Storage, Image,
Placement) raises that service's values for one release. They edit that release's entry in the table
and nothing else. A value both releases share is written once, so raising one release's value never
silently changes the other's. Adopting a newer release swaps the two entries' names and writes the
new release into `actual`.

**Why this priority**: It is what the table is for, but nothing user-visible depends on it in this
feature.

**Independent Test**: Change one service's maximum in the `actual` entry only; confirm `actual`
advertises the new value and `previous` the old one, with no other file edited.

**Acceptance Scenarios**:

1. **Given** a value identical in both releases, **When** the table is read, **Then** that value is
   written once and both entries resolve to it.
2. **Given** a value that differs, **When** the table is read, **Then** each entry holds its own.
3. **Given** a new OpenStack release adopted, **When** the table is updated, **Then** the entry that was
   `actual` is renamed `previous`, the old `previous` is renamed `actual` and receives the new
   release's name and values, and nothing outside the table changes.

---

### User Story 4 - The chart operator picks the release (Priority: P2)

An operator installing Lightstack with the Helm chart sets `apiVersion` to `actual` or `previous`, or
leaves it at its default. A wrong value fails before anything is deployed.

**Why this priority**: The chart is the supported production install; it must expose the setting.

**Independent Test**: Render the chart with each value and with `bogus`.

**Acceptance Scenarios**:

1. **Given** no `apiVersion` value, **When** the chart is rendered, **Then** the configuration holds
   `api_version: actual`.
2. **Given** `apiVersion: previous`, **When** the chart is rendered, **Then** the configuration holds
   `api_version: previous`.
3. **Given** `apiVersion: bogus`, **When** the chart is rendered, **Then** schema validation fails.

---

### User Story 5 - Switching the release keeps the database (Priority: P3)

An operator switches an existing deployment from `actual` to `previous`, or back, and restarts.
The same database serves both; no migration runs, nothing is converted.

**Why this priority**: A switch that needed a migration would make the setting a one-way door.

**Independent Test**: Start on a database with `actual`, create resources, restart with `previous`,
then with `actual` again; read the resources each time.

**Acceptance Scenarios**:

1. **Given** a database last served with `actual`, **When** Lightstack restarts with `previous`,
   **Then** it starts without applying a migration and serves the existing resources.
2. **Given** the schema, **When** it is inspected, **Then** no table, column or migration exists per
   release.

---

### Edge Cases

- **Empty value** (`api_version: ""`): treated as absent, so `actual` applies. Lightstack's other
  optional string settings treat empty as unset, and the chart may render an empty string.
- **Case** (`api_version: Actual`): refused as unknown. Accepted values are exact, lower case.
- **File and environment disagree** (`api_version: previous` in the file, `LIGHTSTACK_API_VERSION=actual`):
  the environment wins, and the startup log names the effective value. A bogus value in either place
  fails startup, even when the other is valid.
- **Microversion exactly at a bound**: accepted, as today. Only values below the minimum or above the
  maximum are refused.
- **Requests without a microversion header, or with `latest`, or with one that does not parse**: they
  resolve as today (constitution register, entries 1 and 2), against the selected entry's bounds.
- **A column only a newer release exposes**: exists for both values; `previous` does not expose it.
  No such column is added by this feature; the rule binds the service tickets.
- **Two Lightstack processes on one database with different values** (multi-node): each serves its own
  setting, unchecked. The database is indifferent. The configuration reference states that every node
  must use the same value; the chart renders one value for all its pods.

## Requirements *(mandatory)*

### Functional Requirements

**Setting**

- **FR-001**: Lightstack MUST accept a top-level configuration setting `api_version` with exactly two
  values, `actual` and `previous`.
- **FR-001a**: The environment variable `LIGHTSTACK_API_VERSION`, when set and non-empty, MUST override
  the file's `api_version`. It is validated exactly as the file's value (FR-003) and documented with
  Lightstack's other environment overrides. Set but empty, it overrides nothing.
- **FR-002**: When `api_version` is absent or empty, Lightstack MUST behave as if it were `actual`.
- **FR-003**: Any other value MUST make configuration loading fail, before any service listens, with a
  message naming both accepted values.
- **FR-004**: At startup Lightstack MUST log the effective `api_version` and the OpenStack release it
  resolves to (e.g. `actual` → `2026.2 Hibiscus`).

**Version table**

- **FR-005**: Lightstack MUST hold, as part of the product (not in the database), one table entry per
  supported OpenStack release. Each entry MUST name its release (e.g. `2026.2 Hibiscus`) and hold, per
  service, every field of that service's version documents that can differ between releases: the
  minimum and maximum version where the service negotiates microversions, the version identifiers its
  documents list with each one's status (`CURRENT`, `SUPPORTED`, …), the `updated` dates, and
  Network's extension aliases. Each Network extension's fixed text (name, description, `updated`) is
  written once beside the table and shared by every entry that lists its alias. Fields identical in
  every release (links, media types) stay with the handlers that build the documents.
- **FR-006**: The table MUST hold exactly two entries, named after what `api_version` selects: `actual`
  and `previous`. Adopting a newer release MUST be a change to the table alone: the two entries swap
  names, and the new `actual` receives the new release's name and values.
- **FR-007**: A value identical in both releases MUST be written once and shared by both entries; only
  differing values are written per release.

**Read path**

- **FR-008**: Each service MUST receive the selected entry when it is constructed, the same way it
  receives the database; no process-wide handle.
- **FR-009**: Every service's version documents (the root document and the versioned one, for Identity,
  Compute, Network, Block Storage, Image and Placement) MUST be built from the selected entry. Network's
  extension list MUST be read from it.
- **FR-010**: Compute's `OpenStack-API-Version` and `OpenStack-API-Minimum-Version` response headers and
  its out-of-range `406` (both bounds and the message) MUST read from the selected entry.
- **FR-011**: For both values, every version document, header and refusal MUST equal what Lightstack
  serves today, field for field, with one exception: Block Storage's root document advertises maximum
  `3.71`, as its `/v3` document already does (today the root says `3.70`). Upstream reports one maximum
  in both documents, and the table holds one Block Storage maximum (FR-007), so the two documents agree.
- **FR-012**: No service handler MUST hold an advertised version value of its own after this feature.
  Microversion thresholds at which a behaviour changes (e.g. "from 2.47 the flavor is embedded") are
  behaviour, not advertised versions, and stay with the behaviour they gate.

**Data**

- **FR-013**: `api_version` MUST select what the APIs expose, never what is stored. The database schema
  MUST be the same for both values; no table, column or migration exists per release.
- **FR-014**: Switching `api_version` on an existing database and restarting MUST NOT require or apply
  a migration.

**Chart**

- **FR-015**: The Helm chart MUST offer a value `apiVersion`, `actual` or `previous`, default `actual`,
  validated by the chart's values schema, and pass it to every Lightstack pod as
  `LIGHTSTACK_API_VERSION`, with the chart's configuration and with `secrets.existingSecret` alike, so
  the value takes effect and a change to it rolls the pods in both. The chart MUST refuse
  `LIGHTSTACK_API_VERSION` in its extra environment, as it refuses `LIGHTSTACK_DB_URL` there: an extra
  variable would silently override `apiVersion`.

**Verification**

- **FR-016**: The unit tests MUST cover both values for every version document and the Compute headers
  and refusal, comparing against today's documents.
- **FR-017**: CI MUST run the contract tests and `test/quick_test.sh` once per value.

**Principles and documentation**

- **FR-018**: Constitution Article I MUST name "the two newest stable OpenStack releases, selected by
  `api_version`" as the compatibility target instead of Flamingo (2025.2). The constitution's
  "OpenStack Version Targeting" section MUST state the same target and point to the version table
  for the per-service versions; it MUST NOT list a release name or version value of its own. A version
  entry records the amendment.
- **FR-019**: The configuration reference, the README, the chart's integration contract and the upgrade
  notes MUST document the setting, its values, its default and the releases they resolve to; the
  upgrade notes MUST state that Flamingo is no longer a target. The configuration reference MUST state
  that every node of a multi-node deployment uses the same value.

### Key Entities

- **OpenStack release entry**: one supported OpenStack release. Holds the release name and, per service,
  every version-document field that can differ between releases (minimum/maximum, version identifiers
  and their statuses, `updated` dates, Network's extension aliases). Shares any value identical to
  another entry's.
- **Network extension description**: an extension's alias with its fixed text (name, description,
  `updated`); written once, referenced by alias from every entry that lists it.
- **Release selector (`api_version`)**: `actual` or `previous`; each points to one release entry. The
  operator's only control.
- **Selected entry**: the release entry `api_version` resolves to at startup; handed to every service.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: With the setting absent, `actual` and `previous`, Lightstack starts and logs the resolved
  release in 3 of 3 runs; with any other value it refuses to start in 3 of 3 runs, naming both values.
- **SC-002**: For both values, 100% of version documents across the six services, and Compute's version
  headers and refusals, equal today's, Block Storage's root maximum (`3.70` → `3.71`, FR-011) aside.
- **SC-003**: Zero advertised version values remain in service handlers; each lives in exactly one
  place, the table.
- **SC-004**: Raising one service's value for one release touches one table entry and no other file.
- **SC-005**: Switching `api_version` on a populated database and restarting applies zero migrations and
  loses zero resources.
- **SC-006**: Unit tests, contract tests and the quick integration suite pass for both values.
- **SC-007**: Rendering the chart with an unknown `apiVersion` fails validation in 1 of 1 attempts.

## Clarifications

### Session 2026-12-14

- Q: Block Storage advertises `3.70` at its root and `3.71` at `/v3`; one shared value and "advertised
  unchanged" collide. Which wins? → A: one value, `3.71`; the root document changes from `3.70` to
  `3.71` in this feature. Resolving it here keeps the feature independent of any other ticket.
- Q: The constitution's "OpenStack Version Targeting" section repeats Flamingo and the per-service
  ranges. What happens to it? → A: Its list is obsolete. The section states the target (the two newest
  stable releases, selected by `api_version`) and points to the version table; no numbers remain in the
  constitution (FR-018).
- Q: Which version-document fields does a table entry hold? → A: Every field that can differ between
  releases: ranges, version identifiers with their statuses, `updated` dates, Network's extension
  aliases. Extension text is written once beside the table; links and media types stay in the
  handlers (FR-005).
- Q: Is there an environment override for `api_version`? → A: Yes, `LIGHTSTACK_API_VERSION`, overriding
  the file and validated the same way; the chart refuses it in its extra environment (FR-001a, FR-015).
- Q: What happens when nodes run different values? → A: Multi-node is out of scope. No check; the
  configuration reference states that every node uses the same value (FR-019).
- Q (2026-12-14, during implementation): Should the entries be named after their release with a
  mapping line (`actual, previous = hibiscus, gazpacho`)? → A: No. The entries are named `actual` and
  `previous`; adopting a newer release swaps their names and writes the new release into `actual`, so
  no mapping line exists (FR-006, US3 scenario 3).

## Assumptions

- **Release names** are as of 2026-12-13: `actual` = 2026.2 Hibiscus, `previous` = 2026.1 Gazpacho.
  Both entries start with the values the services advertise today; each service ticket of epic #672
  raises its own entry's values together with the behaviour behind them.
- **Only Compute negotiates microversions today.** Block Storage and Placement advertise a range but
  never read the request header; adding negotiation there belongs to the separate bug ticket or their
  service tickets. This feature moves Compute's header and refusal; the others' documents only.
- **Identity, Network and Image advertise version identifiers, not microversion ranges** (Identity
  `v3.14`, Network `v2.0`, Image `v2.9`). The table holds what each service advertises, in that
  service's own form.
- **Block Storage's extension list** is not in the table: the ticket names only Network's extension
  list, and the epic's Block Storage ticket decides Block Storage's.
- **Today's inconsistencies stay**, Block Storage's root maximum aside (FR-011): Identity's root document hard-codes a `localhost` self
  link, Image lists one version where upstream lists several, and so on. They belong to the separate bug
  ticket and the service tickets.
- **The constitution** lives at `.specify/memory/constitution.md` (the ticket says `memory/`).
- **CI**: every job that runs the contract tests or the quick suite today runs once per value, selecting
  it with `LIGHTSTACK_API_VERSION`; matrix or repeated step is a planning decision.
- **Horizon images per release** (compose files, verification chart) are verification work, not this
  feature. Where a current document states the target, it names the two releases; until that work
  is done, no current document claims a Horizon image Lightstack is verified with. Historical
  documents (CHANGELOG, earlier specs, dated reports) are not rewritten.
- **The chart value is named `apiVersion`** as the ticket decides, despite resembling Kubernetes'
  `apiVersion` field; it lives under `.Values`, where it does not collide.

## Out of Scope

- Per-service values and behaviour (the service children of epic #672).
- Fixing today's version inconsistencies (the separate bug ticket), Block Storage's root maximum aside
  (FR-011): one table value cannot advertise two maximums.
- Microversion negotiation for services that do not negotiate today.
- Per-release Horizon images.
- Multi-node: detecting or refusing nodes that run different `api_version` values.

# Implementation Plan: Usage Reports — Paging and Upstream Parity

**Branch**: `bugfix/667` | **Date**: 2026-12-08 (revised after clarifications Q4–Q8) | **Spec**: [spec.md](spec.md)
**Input**: Feature specification from `docs/specs/035-tenant-usage-paging/spec.md` (cobaltcore-dev/cloud-storage#667)

## Summary

Today both usage handlers in `internal/nova/tenant_usage.go` run one query over every live
instance. They ignore `limit`, `marker`, `start`, `end` and `detailed`, count from creation and sum
flavor figures without hours. Horizon's paging loop never ends, and its figures are wrong.

The fix brings both handlers to upstream's contract:

1. **Deleted instances are kept.** A new table, `deleted_instances`, is written in the deleting
   transaction and swept with the action records.
2. **One query.** A single builder covers live instances and deleted records, filtered by the
   window, ordered by `(project_id, id)`, continued after the marker and capped by `limit`.
3. **Upstream figures.** Hours inside the window, hour-weighted totals, the flavor name, the launch
   time, the VM state and `terminated`.
4. **Upstream checks.** The window formats and order, `limit`, `marker`, and unknown parameters from
   2.75.
5. **Upstream shape.** `{}` for an empty page, `detailed` on index, and `next` links on a full page.

**Size:**
- 1 migration fragment pair;
- 1 handler file rewritten;
- 1 statement in the delete transaction;
- 1 statement in the sweep;
- 2 microversion constants;
- tests on both backends, 2 existing tests adjusted, 1 contract test.

No new module, no new setting.

## Technical Context

**Language/Version**: Go 1.27.3 (`go.mod`)
**Primary Dependencies**: gin, `internal/database` (pgx/pgxpool, `modernc.org/sqlite`),
`google/uuid`, `internal/common` (`BaseURL`, `SendError`, `QuotaTargetProject`, `RequireAdmin`).
Contract test: gophercloud v1.14.1 `compute/v2/extensions/usage`. **No new module.**
**Storage**: PostgreSQL or SQLite. New table `deleted_instances`, as a fragment pair in
`migrations/next/` (`.postgres`/`.sqlite`). Reads `instances`, `flavors`, `deleted_instances`.
**Testing**: `go test` on both backends via `LIGHTSTACK_TEST_DB_URL`. In `internal/nova`: `testPool`,
`requireDB`, `newNovaTestRouter`, `doReq`. In `internal/database`: `TestSchemaParity`,
`TestFragmentsApplyInOrder`, `TestSQLConstructs`. Plus `test/contract/nova`, and one Horizon pass on
the stub-mode compose stack (Q3).
**Target Platform**: Linux server; stub mode is enough for every check.
**Project Type**: single Go binary (web service)
**Performance Goals**: a page reads at most 1000 rows. Show narrows both branches of the union by
project (`idx_instances_project_id`, `idx_deleted_instances_project_id`); the index sorts the union
whole, which is fine at Lightstack's scale. The marker is two primary-key lookups at most.
**Constraints**:
- authorization unchanged (FR-021);
- identical on both backends (FR-022);
- the insert of the deleted record stays inside the existing delete transaction and does no outside
  work (Article II);
- every time the report compares is written and bound in UTC, whatever the host's zone (research R6).
**Scale/Scope**:
- production files: `internal/nova/tenant_usage.go` (rewritten), `internal/nova/microversion.go`
  (+2 constants), `internal/nova/handlers.go` (`deleteServerRecords`, +1 statement),
  `internal/nova/state_reconciler.go` (+1 statement);
- migration: one fragment pair per backend;
- tests: `internal/nova/tenant_usage_db_test.go` (rewritten and extended),
  `internal/nova/operator_surfaces_test.go` (1 subtest fixture),
  `test/contract/nova/tenant_usage_test.go`;
- docs: `CLAUDE.md` (table count), `docs/compatibility/HORIZON_COMPATIBILITY_REPORT.md`,
  `docs/UPGRADING.md` (behaviour change).

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| Article / gate | Verdict | Note |
|---|---|---|
| I. Flamingo API compatibility | PASS | Removes nine differences from upstream: paging, plus the eight in the spec's Background. Introduces none. The elevated marker lookup (Q2) and deleted-instance markers (Q6) are upstream's behaviour. Two limits are not new divergences: deleted instances are kept only for the retention period (upstream keeps them until an operator archives or purges), and a project's deletion skips the record because of a pre-existing bypass that is out of scope. Neither changes what a client sees for an instance whose record exists. |
| II. Synchronous operations | PASS | The record is written in the delete's own transaction, with no outside work. The sweep is the existing periodic reconciliation pass that the article already permits. |
| III. Fail-fast | PASS | At most three queries per request, all bounded. |
| IV. Multi-mode | PASS | Mode-independent; `launched_at` is set in stub mode too (`internal/nova/handlers.go:1565`). |
| V. Project isolation | PASS | Who may read which report is unchanged. A marker from another project only reveals that its id exists, as upstream does (Q2). A deleted project's records are visible only in the administrator's every-project report (Q8). |
| VI. Single binary | PASS | — |
| Forbidden patterns | PASS | No queue or worker; the sweep runs inside the existing reconciler. |
| Test-first | PASS | The user approves the test strategy first (tasks T008). Each story's database tests, and the gophercloud contract tests for US2 and US3, are then seen failing on both backends before any production change (FR-023, quickstart §1). |
| Migrations reversible, both backends | PASS | One fragment pair per backend, each with an up and a down (`DROP TABLE`). `TestFragmentsApplyInOrder` and `TestSchemaParity` cover them. |
| Both backends exercised | PASS | SQL and schema change; every database test runs on both. |
| Horizon tested (UI-affecting) | PASS | FR-024, quickstart §4. |
| Backwards compatibility | PASS, documented | The responses change at existing microversions, toward upstream. That is not a breaking change needing a microversion bump: upstream defines this behaviour at these same versions (2.1–2.90), so a Lightstack-only bump would itself diverge (Article I) and cannot go past Flamingo's 2.90. These are bug fixes toward the defined contract. `docs/UPGRADING.md` records them, per the project's rule against compatibility shims (no flag keeps the old sums). |
| Simplicity / YAGNI | PASS | One query builder and one table. No generic pager, and no VM-state field added to servers. |
| I, for User Story 7 | PASS | Removes a divergence: a project's deletion now leaves the services' resources, as upstream. The rollback refusing while such resources exist is not a divergence; it is the down migration's limit. |
| Migrations reversible, for User Story 7 | PASS, bounded | Up and down on both backends. Down cannot restore a reference to a project that no longer exists, so it is refused, whole, while one does (research R17). |

No violations. Complexity Tracking is empty.

**Post-design re-check (after Phase 1)**: unchanged, all PASS. Contract C1–C6 adds only upstream's
fields, links and `400`s.

## Design

### D1 — Version gates

`microversionUsagePaging = microversion{2, 40}` and `microversionStrictQuery = microversion{2, 75}` in
`internal/nova/microversion.go` (research R1).

### D2 — Request reading: the query first, then the request

In `tenant_usage.go`, `checkUsageQuery(c, index)` refuses what upstream's query schema refuses, before
the policy, as its validation decorator runs first: unknown keys at ≥ 2.75 (R11), then a `limit` that is
not a non-negative integer at ≥ 2.40 (R2). After the policy, `readUsageRequest(c, pool, index)` returns
the window, the effective limit, whether paging applies, the marker position and `detailed`:

1. the window (R7);
2. `limit`'s value at ≥ 2.40 (R2);
3. `marker` at ≥ 2.40 (R3).

Both handlers call it after their authorization step, so a refused caller never reaches a lookup.

### D3 — The query

`usageQuery(req, project string) (sql string, args []any)` renders R8's `UNION ALL` with the
optional project predicate, keyset and `LIMIT`, numbering its own placeholders. Show passes the
target project; index passes `""`.

### D4 — Rows to entries

`sumUsage` is reshaped around R9. It scans the union's columns and computes each instance's hours
against the window and one clock reading. It maps the state (R10), groups by project in row order and
weights the totals. It also returns the row count and the last id for the link. The entry renders
`start`/`stop` from the window, and `server_usages` only on show or with `detailed`.

Show with no rows answers `{"tenant_usage": {}}` (FR-018). Index with no rows answers
`{"tenant_usages": []}`.

### D5 — Next link

As before (R12). It is attached when `paged && limit > 0 && rows == limit`.

### D6 — Writing the record

`deleteServerRecords` (`internal/nova/handlers.go`) runs R4's `INSERT … SELECT` right before
`DELETE FROM instances`, inside the same transaction. A failed insert fails the deletion, as every
other statement in that transaction does.

### D7 — Sweeping the records

`reclaimActionHistory` (`internal/nova/state_reconciler.go`) also deletes `deleted_instances` rows
whose `terminated_at` is before its cutoff, under the same guard and in the same log shape (R5).

### D8 — Migration

Run `make migration-fragment TICKET=667 NAME=deleted-instances` and rename the result to
`.postgres.up/.down` and `.sqlite.up/.down`. PostgreSQL: the R4 table with `uuid`/`timestamp`/
`varchar` and two indexes. SQLite: `STRICT`, `TEXT` ids and times, length `CHECK`s, and the same
indexes. Down: `DROP TABLE deleted_instances`.

### D9 — Project deletion leaves the services' resources (User Story 7)

A second fragment pair of the same ticket, `<UTC>-667-project-delete-keeps-resources`
(research R16, R17):
- **PostgreSQL:** drops the 16 constraints.
- **SQLite:** a `-- lightstack:foreign-keys-off` file that rebuilds the 16 tables without their
  `projects` reference. The `CREATE TABLE` and `CREATE INDEX` text is generated from
  `migrations/001_baseline.sqlite.up.sql` by a small script kept out of the repo; the output is
  checked in and reviewed.
- **Down:** restores each reference on both backends, and refuses while a resource of a deleted
  project exists.

`DeleteProject` (`internal/keystone/handlers.go`) is unchanged: its `DELETE FROM projects` now only
cascades to `role_assignments` and `credentials`.

### D10 — The migrator accepts foreign keys off in a fragment (FR-030)

Research R18. The changes:
- **Fragment reading** (`internal/database/migrate_fragments.go`): `readFragments` records whether a
  `.sqlite` fragment's first line is the marker, and refuses it on a `.postgres` or plain fragment.
- **Assembly:** `fragmentBody` strips the marker; `assembleOpen` and `renderRelease` put it on the
  SQLite file's first line when any of its fragments carried it.
- **Header** (`internal/database/migration_body.go`): a marked migration's header line is the marker
  itself (`headerFor`), as a numbered marked file's is; the readers stay as they are.
- **Tests** in `internal/database`: a marked demo fragment applied, rolled back and frozen on SQLite;
  a dangling reference refused; the marker refused on PostgreSQL and on a non-first line.

### D11 — Test fixtures stop relying on the cascade

`dbtest.DeleteProject` (research R19) replaces the 42 `DELETE FROM projects` cleanups; it is shared
across packages through `internal/database/dbtest`.

## Project Structure

### Documentation (this feature)

```text
docs/specs/035-tenant-usage-paging/
├── spec.md
├── plan.md              # this file
├── research.md          # R1–R15
├── data-model.md
├── quickstart.md
├── contracts/
│   └── os-simple-tenant-usage.md   # C1–C6
├── checklists/
│   └── requirements.md
└── tasks.md             # next phase
```

### Source Code (repository root)

```text
migrations/next/
├── <UTC>-667-deleted-instances.postgres.up.sql / .down.sql
└── <UTC>-667-deleted-instances.sqlite.up.sql   / .down.sql
internal/nova/
├── microversion.go             # D1
├── tenant_usage.go             # D2–D5
├── handlers.go                 # D6 (deleteServerRecords)
├── state_reconciler.go         # D7
├── retention_test.go           # + TestReclaimDeletedInstances (D7)
├── operator_surfaces_test.go   # fixture for "admin may name any project" (R14)
├── tenant_usage_fixtures_test.go          # shared fixtures
├── tenant_usage_db_test.go                # US3 figures (rewritten)
├── tenant_usage_paging_db_test.go         # US2 show
├── tenant_usage_paging_marker_db_test.go  # US2 markers
├── tenant_usage_paging_index_db_test.go   # US2 index
├── tenant_usage_window_db_test.go         # US3 window, {}, state map
├── tenant_usage_deleted_db_test.go        # US3 deleted-instance record
├── tenant_usage_request_db_test.go        # US4 refusals
├── tenant_usage_detailed_db_test.go       # US5 detailed
└── tenant_usage_legacy_db_test.go         # US6 below 2.40
test/contract/nova/
└── tenant_usage_test.go        # RED in US2 (paging) and US3 (window, figures)
internal/database/
├── migrate_fragments.go, migration_body.go   # D10
└── dbtest/                                    # D11: DeleteProject
internal/keystone/                             # DeleteProject: tests for FR-025–FR-028
migrations/next/
└── <UTC>-667-project-delete-keeps-resources.{postgres,sqlite}.{up,down}.sql   # D9
docs/
├── compatibility/HORIZON_COMPATIBILITY_REPORT.md
└── UPGRADING.md
CLAUDE.md                       # 77 → 78 tables
```

**Structure Decision**: single Go module, existing `internal/nova` package. The VM-state map stays in
`tenant_usage.go`, because the report is its only user. Servers expose no VM state today.

## Risks

| Risk | Mitigation |
|---|---|
| `UNION ALL` branch types on PostgreSQL (`NULL` columns) | Explicit casts from the set SQLite translates; `TestSQLConstructs` |
| Wall-clock `timestamp` on PostgreSQL vs UTC on SQLite (R6) | Every compared time written and bound in UTC; launch times written before the change on a non-UTC PostgreSQL host stay off by its offset |
| A Go `time.Parse` accepting more than upstream | Pattern check before parsing (R7) |
| Existing tests pin wrong figures | Rewritten in the RED step (R14); their new expectations are hand-computed |
| Index tests see other packages' rows | Assert on own projects; N+1 on show (R15) |
| Clients that read today's plain sums | `docs/UPGRADING.md` entry; Horizon and the CLI already expect hours |
| An insert failure now blocks a server delete | It runs in the transaction that already deletes ports, volumes and floating IPs; the same failure modes as its neighbours |

## Complexity Tracking

None.

# Research: Usage Reports — Paging and Upstream Parity

**Feature**: [spec.md](spec.md) | **Plan**: [plan.md](plan.md) | **Date**: 2026-12-08 (revised after
clarifications Q4–Q8 widened the scope)

Upstream sources read at `stable/2025.2` (Flamingo, the constitution's target): Nova
`nova/api/openstack/compute/simple_tenant_usage.py`, `…/views/usages.py`,
`…/schemas/simple_tenant_usage.py`, `nova/api/openstack/common.py` (`get_limit_and_marker`,
`_get_collection_links`, `_get_next_link`, `_STATE_MAP`), `nova/api/validation/` (query schema
messages), `nova/api/validation/parameter_types.py`, `nova/db/main/api.py`
(`instance_get_active_by_window_joined`), `nova/exception.py`; Horizon
`openstack_dashboard/api/nova.py`; gophercloud v1.14.1 `openstack/compute/v2/extensions/usage`.

## R1 — Version gates

**Decision**: Two new constants in `internal/nova/microversion.go`, beside
`microversionDeletedInstanceActions` and `microversionCreateImageID`:
`microversionUsagePaging = microversion{2, 40}` and `microversionStrictQuery = microversion{2, 75}`,
read through `requestedMicroversion(c).atLeast(…)`.

**Rationale**: Upstream's `index`/`show` take `limit`/`marker` and add links only from 2.40, and use
`additionalProperties: False` query schemas from 2.75. With no header, Lightstack resolves to 2.90
(register entry 2), so both apply to a client that does not negotiate.

## R2 — `limit`

**Decision**: At ≥ 2.40 only. Absent → 1000; `0` → 0 (no rows, no link); `> 1000` → 1000; a value
that is not `^[0-9]+$` → `400` `Invalid input for query parameters limit. Value: <v>. '<v>' does not
match '^[0-9]*$'`. Below 2.40: 1000, `limit`/`marker` ignored. The format is checked with the unknown
keys, before the policy and the window, as upstream's `@validation.query_schema` runs before the method.

**Rationale**: `get_limit_and_marker` = `min(max_limit, params.get('limit', max_limit))`; the 2.40
schema types `limit` as `non_negative_integer` (integer or digit string, `minimum: 0`); the query
validator words a failure `Invalid input for query parameters %(path)s. Value: %(value)s.
%(message)s`. `common.ParsePagination` is not reused: it swallows bad values (FR-003 forbids that).

## R3 — Marker lookup: live instances, then deleted-instance records

**Decision**:
1. `uuid.Parse` the marker; failure → `400` `Marker <marker> could not be found.` without a query.
2. `SELECT project_id, id FROM instances WHERE id = $1`, any project.
3. Not found → `SELECT project_id, id FROM deleted_instances WHERE id = $1`.
4. Not found → `400` as in 1.

The pair (project id, id) is the position. No window predicate on the lookup.

**Rationale**: Upstream `_instance_get_by_uuid(context.elevated(read_deleted='yes'), marker)` →
`MarkerNotFound`; no window filter on the marker (clarifications Q2, Q6). Parsing first avoids
PostgreSQL's cast error on a `uuid` column and normalises case for SQLite's text ids. The
action-record fallback of the first revision is gone (Q6).

## R4 — The deleted-instance table

**Decision**: A new table `deleted_instances`, one fragment pair per backend
(`make migration-fragment TICKET=667 NAME=deleted-instances`, renamed to `.postgres`/`.sqlite`
because it is a `CREATE TABLE`):

| Column | PostgreSQL | SQLite | Note |
|---|---|---|---|
| `id` | `uuid` PK | `TEXT` PK | the instance's id |
| `project_id` | `uuid NOT NULL` | `TEXT NOT NULL` | **no foreign key** (Q8) |
| `name` | `varchar(255) NOT NULL` | `TEXT` + length `CHECK` | |
| `flavor_name` | `varchar(255)` | `TEXT` + `CHECK` | NULL → `""` in the report |
| `vcpus`, `memory_mb`, `local_gb` | `integer` | `INTEGER` | NULL without a flavor |
| `launched_at` | `timestamp` | `TEXT` | NULL if never launched |
| `terminated_at` | `timestamp NOT NULL` | `TEXT NOT NULL` | |

Index on `terminated_at` (the sweep) and on `(project_id, id)` (the report's order). Written by
`INSERT INTO deleted_instances … SELECT i.id, i.project_id, i.name, f.name, f.vcpus, f.ram_mb,
f.disk_gb, i.launched_at, $2 FROM instances i LEFT JOIN flavors f ON f.id = i.flavor_id WHERE i.id =
$1` inside `deleteServerRecords` (`internal/nova/handlers.go`), immediately before its
`DELETE FROM instances`, so it commits or rolls back with the deletion (FR-017). `$2` is `time.Now()`,
the convention `launched_at` is written with.

**Rationale**: One delete path (`deleteServerRecords` is the only `DELETE FROM instances`); a
`SELECT`-fed insert copies `launched_at` verbatim, so both columns share a time convention on each
backend (R6). `timestamp`, not `timestamptz`, for the same reason: `instances.launched_at` is
`timestamp`, and the report compares both tables against the same bound values. The migration
README's own rule for `CREATE TABLE` puts it in a per-backend pair; the SQLite file renders it as the
baseline generator does (`STRICT`, text ids and times, length `CHECK`s). `CLAUDE.md`'s table count
(77) moves to 78 and `TestSchemaParity` must see the table on both.

**Alternatives considered**: soft delete on `instances` (rejected in Q4); a JSON snapshot column
(not portable under `TestSQLConstructs`).

## R5 — Retention

**Decision**: `StateReconciler.reclaimActionHistory` (`internal/nova/state_reconciler.go`) also runs
`DELETE FROM deleted_instances WHERE terminated_at < $1` with the same cutoff, under the same
`retention <= 0` guard (no reclaim) and the same logging shape.

**Rationale**: Q5 — one setting, one sweep. `retention <= 0` already means "keep" for action records.

## R6 — Time convention

**Finding**: PostgreSQL stores a `time.Time` in a `timestamp` column as its wall clock, dropping the
zone (pgx `discardTimeZone`); SQLite stores UTC (`internal/database/sqlite_values.go` `formatTime`).
Go's `time.Now()` is local, so on PostgreSQL on a non-UTC host every launch time Lightstack wrote was
a local wall clock, while the window a client sends and the database's own `now()` defaults are UTC.
On this CET development host an instance launched within the last hour would sort into the future
and drop out of a report.

**Decision** (corrected during implementation, 2026-12-08): every time the report compares is written
and bound in UTC — the two `launched_at` writes in `internal/nova/handlers.go`, the deleted record's
`terminated_at`, the lowered `end`, and the deleted-instance sweep's cutoff. The window is filtered in
SQL with bound UTC values and hours are computed in Go against one UTC clock reading. Launch times
written before this change on a non-UTC PostgreSQL host stay off by the host's offset; the action
records' own cutoff is unchanged.

## R7 — The window

**Decision**: `start`/`end` read as the first value of each (`c.Query`); an empty value counts as
absent, as Python's `parse_qs` drops blanks. Accepted forms, checked by pattern then parsed as UTC:
`YYYY-MM-DDTHH:MM:SS`, `YYYY-MM-DDTHH:MM:SS.f{1,6}`, `YYYY-MM-DD HH:MM:SS.f{1,6}`. A pattern check
is needed because Go's `time.Parse` accepts fractional seconds the layout does not name, and up to
nine digits. Defaults: `start` = the request's clock reading, `end` = a later reading, so both-absent
never fails the `start < end` check (upstream parses them one after the other). Then `end` is lowered
to now. Errors: `400` `Invalid datetime string: Datetime is in invalid format` (`InvalidStrTime`),
`400` `Invalid start time. The start time cannot occur after the end time.`

Filter (FR-011): live — `i.launched_at IS NOT NULL AND i.launched_at < $end`; deleted — the same and
`d.terminated_at > $start`. Hours (FR-012): `min(end, terminated) − max(start, launched)`, in hours.

**Rationale**: `_get_datetime_range`, `_parse_datetime`, `_hours_for`,
`instance_get_active_by_window_joined` (`launched_at < end`, `terminated_at IS NULL OR > begin`).
An unlaunched instance never satisfies `launched_at < end`, so it is never listed.

## R8 — The query

**Decision**:

```sql
SELECT u.* FROM (
  SELECT i.project_id, i.id, i.name, i.status, i.launched_at, NULL AS terminated_at,
         f.name, f.vcpus, f.ram_mb, f.disk_gb
    FROM instances i LEFT JOIN flavors f ON f.id = i.flavor_id
   WHERE i.launched_at IS NOT NULL AND i.launched_at < $end [AND i.project_id = $p]
  UNION ALL
  SELECT d.project_id, d.id, d.name, NULL, d.launched_at, d.terminated_at,
         d.flavor_name, d.vcpus, d.memory_mb, d.local_gb
    FROM deleted_instances d
   WHERE d.launched_at IS NOT NULL AND d.launched_at < $end AND d.terminated_at > $start
         [AND d.project_id = $p]
) u
[WHERE (u.project_id, u.id) > ($mp, $mi)]
ORDER BY u.project_id, u.id
LIMIT $n
```

The `NULL` columns take explicit casts where PostgreSQL needs a type for a `UNION` branch; the
casts are in the set SQLite translates. One builder renders it for show and index so the order, the
keyset and the window cannot drift.

**Rationale**: Upstream's `paginate_query(…, ['project_id', 'uuid'], marker=…)` is this keyset over
the windowed set. Row-value comparison already runs on both backends
(`serverFilter.beforeKeyset`). An id is in at most one of the two tables, so `UNION ALL` never
duplicates. `LIMIT 0` returns nothing on both.

## R9 — Figures and fields

| Field | Rule | Upstream |
|---|---|---|
| `hours` | R7 | `_hours_for` |
| `total_hours` | Σ hours | same |
| `total_vcpus_usage` | Σ vcpus × hours | same |
| `total_memory_mb_usage` | Σ memory_mb × hours | same |
| `total_local_gb_usage` | Σ local_gb × hours | same |
| `flavor` | flavor name, `""` without one | `flavor.name` or `''` |
| `vcpus`, `memory_mb`, `local_gb` | flavor figures, 0 without; `local_gb` = disk (no ephemeral in Lightstack) | `root_gb + ephemeral_gb` |
| `started_at` | launch time | `launched_at` |
| `ended_at` | termination time or `null` | `terminated_at` |
| `uptime` | whole seconds, launch → termination or now | same |
| `state` | `terminated` if ended, else the VM state (R10) | `vm_state` / `terminated` |
| `start`, `stop` (entry) | the window after the lowering | same |

Totals stay page-local (`sumUsage` keeps grouping by project over the page's rows). Timestamps keep
today's `2006-01-02T15:04:05.000000` rendering.

## R10 — VM state from server status

**Decision**: a fixed map, the reverse of upstream's `_STATE_MAP` defaults: `ACTIVE`→`active`,
`BUILD`→`building`, `SHUTOFF`→`stopped`, `VERIFY_RESIZE`→`resized`, `PAUSED`→`paused`,
`SUSPENDED`→`suspended`, `RESCUE`→`rescued`, `ERROR`→`error`, `SHELVED`→`shelved`,
`SHELVED_OFFLOADED`→`shelved_offloaded`, `SOFT_DELETED`→`soft-delete`, `REVERT_RESIZE`→`resized`
(upstream derives it from a resized server); the task-derived statuses `REBOOT`, `HARD_REBOOT`,
`REBUILD`, `PASSWORD`, `MIGRATING`, `RESIZE` → `active`.
A status outside the map → its lower-case self, so nothing is silently reported as `active`.

**Rationale**: statuses Lightstack writes today (counted in `internal/nova`): `ACTIVE`, `ERROR`,
`SHUTOFF`, `SUSPENDED`, `SHELVED`, `BUILD`, `VERIFY_RESIZE`, `REBOOT`, `HARD_REBOOT`, `RESCUE`,
`REBUILD`, `PAUSED`. No server representation exposes a VM state yet, so this map is new and lives
with the usage report until a second user exists.

## R11 — Empty page, `detailed`, strict query

- **Empty show (FR-018)**: when the page holds no instance, `{"tenant_usage": {}}` — no links, since
  an empty page is never full unless `limit=0`, which carries none.
- **`detailed` (FR-019)**: index includes `server_usages` iff the first `detailed` value is exactly
  `1`; the last `instance_id` for the link is taken from the page's rows, not from the rendered
  entries.
- **Strict query (FR-020)**: from 2.75, any key of `c.Request.URL.Query()` outside {`start`, `end`,
  `limit`, `marker`} (+ `detailed` on index) → `400` `Additional properties are not allowed ('<a>',
  '<b>' were unexpected)` (`was` for one), keys sorted. Checked before anything else, as upstream's
  schema decorator runs before the handler. Below 2.40, `limit`/`marker` are simply unread.

## R12 — The next link

Unchanged from the first revision: when `paged && limit > 0 && rows == limit`,
`[{"rel": "next", "href": common.BaseURL(c, 8774) + c.Request.URL.Path + "?" + q.Encode()}]`, `q` the
request's query with `marker` set to the last row's id; `Encode` sorts keys, as upstream sorts
`request.params`.

## R13 — Clients

- **Horizon 2025.2** pins 2.40, sends `start`/`end` from `datetime.isoformat()` (format 1 or 2) and
  `detailed=1` on index, no `limit`; loops on the last `instance_id` until a page has none, and tolerates
  `{}` (`hasattr(usage, 'server_usages')`). Its Usage Summary reads `total_vcpus_usage` as vCPU-hours.
- **gophercloud v1.14.1** sends times as `2006-01-02T15:04:05.999999` (format 2), follows the
  `…_links`. The contract test's `time.RFC3339` values (`Z`/offset) become `400` — the test changes.
- **OSC** `usage list`/`usage show` send `start`/`end`; `usage list` asks for details.

## R14 — Tests that pin today's behaviour

| Test | Today | Change |
|---|---|---|
| `TestTenantUsageTotals` (`tenant_usage_db_test.go`) | instances with `created_at` only, plain sums | rewritten: `launched_at`, an explicit window, hour-weighted totals |
| `TestTenantUsageConfidentiality` "admin may name any project" (`operator_surfaces_test.go:499`) | expects B's id in the body of a report for a project without launched instances | fixture gets a launched instance in B, or the assertion accepts `{}` |
| `TestTenantUsageReadError` (`failure_injection_db_test.go`) | read failure → 500 | unchanged; must stay green |
| `test/contract/nova/tenant_usage_test.go` | `time.RFC3339` window | upstream format; paging via gophercloud |
| `test/cli/suites/compute.sh` `osc usage list` | smoke | unchanged |

## R15 — Test design

- Database tests on both backends via `LIGHTSTACK_TEST_DB_URL`, through `newNovaTestRouter`/`doReq`
  with `OpenStack-API-Version`. Fixtures insert `instances` with explicit `launched_at` and
  `deleted_instances` rows directly, in fresh projects; the delete-writes-a-record test goes through
  `DELETE /v2.1/servers/{id}` instead.
- Every request names an explicit window so hours are deterministic; tolerance one second's worth of
  hours (SC-005).
- The index sees other packages' fixtures: index tests page through everything and assert on their
  own projects only; "N+1 requests" is asserted on show.
- The sweep test drives `reclaimActionHistory` with a short retention.

## R16 — Project deletion: what upstream does (User Story 7)

Keystone's project delete removes the project, its role assignments, and — through its own cleanup —
its credentials; it emits a notification and nothing else. Nova, Neutron, Cinder and Glance never learn
of it: their rows keep the project id, an administrator still lists and deletes them, and a deleted
project's usage stays in `os-simple-tenant-usage`. Lightstack's baseline instead ties 18 tables to
`projects` with foreign keys: 17 `ON DELETE CASCADE` and one, `images.project_id`, `ON DELETE SET NULL`.

**Decision** (the two clarifications of 2026-12-08 on project deletion): drop the 16 constraints on service-owned tables
and on
`quotas`; keep `role_assignments_project_id_fkey` and `credentials_project_id_fkey`.

| Table | Constraint | Today |
|---|---|---|
| `instances`, `server_groups` | `<table>_project_id_fkey` | CASCADE |
| `networks`, `subnets`, `ports`, `routers`, `floating_ips`, `port_forwardings`, `security_groups`, `subnet_pools`, `address_scopes` | same | CASCADE |
| `volumes`, `snapshots`, `volume_groups` | same | CASCADE |
| `images` | `images_project_id_fkey` | SET NULL |
| `quotas` | `quotas_project_id_fkey` | CASCADE |

Nothing else references `projects`, and the SQLite baseline has no triggers to carry over. Lightstack's
listings never join `projects` (checked: the one join is Keystone's role-assignment listing, a `LEFT
JOIN`), so a resource whose project is gone stays listed. `common.ResolveProjectRef` and Neutron's
`ownerOf` still answer "unknown project" for a deleted one by name, and Neutron's `ownerOf` when a
resource is created for it; that is SPEC-023's choice and unchanged. An administrator naming a deleted
project's id in the usage show or the quota delete is taken at the id (`common.TargetProjectAllowGone`),
as upstream never looks the project up there.

## R17 — The migration

**PostgreSQL** (`.postgres.up.sql`): `ALTER TABLE <t> DROP CONSTRAINT <t>_project_id_fkey;` × 16. Down:
`ALTER TABLE … ADD CONSTRAINT … FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE`
(`SET NULL` for `images`), which fails — and rolls the whole down back — while a resource of a deleted
project exists: a rollback cannot invent the project it belonged to.

**SQLite** (`.sqlite.up.sql`): SQLite cannot drop a constraint, so each of the 16 tables is rebuilt
(create `<t>_new` without the `projects` reference, copy, drop `<t>`, rename, recreate its indexes),
as the baseline renders it. Most of them are referenced by other tables, so the file runs with foreign
keys off and `PRAGMA foreign_key_check` before commit (`internal/database/migrate_notx.go`). Down
rebuilds them with the reference back and is refused the same way as on PostgreSQL. The `CREATE TABLE`
text is generated from `migrations/001_baseline.sqlite.up.sql` so the rebuilt tables match the
baseline's columns, `CHECK`s, keys and indexes exactly; `TestSchemaParity` compares the result with
PostgreSQL.

## R18 — Foreign keys off in a fragment (FR-030)

Today the marker `-- lightstack:foreign-keys-off` must be a file's first line, and an assembled or
frozen release migration's first line is its header, so a fragment cannot use it (migrations README).
**Decision** (revised during implementation): a `.sqlite` fragment may start with the marker. The
open release migration and the frozen release migration of the SQLite backend then take the marker
as their header line, above the checksum — the shape a numbered marked file already has (the
existing `migrate_notx_test.go` builds them so), so no reader changes. A first draft put the marker
above an unchanged header; it broke that established shape, and was dropped. The marker is stripped
from the fragment's body, so the body and its checksum are those of the SQL alone; the header's text
is informational, since a migration's kind comes from its file name. A PostgreSQL or plain fragment
with the marker is refused, as is the marker on any line but a fragment's first. Down files follow the
same rule.

## R19 — Test fixtures

42 statements in 32 test files delete a project and rely on the cascade to remove what it owned. A
shared helper in `internal/database/dbtest`, `DeleteProject(ctx, db, id)`, deletes the project's rows
from the 16 tables, `deleted_instances` and `instance_actions`, children first, then the project; every
call site moves to it. Tests that assert today's cascade on purpose are rewritten to assert FR-025/026.

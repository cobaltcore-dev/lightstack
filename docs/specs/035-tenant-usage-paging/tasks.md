# Tasks: Usage Reports — Paging and Upstream Parity

**Input**: `docs/specs/035-tenant-usage-paging/` — plan.md (D1–D8), spec.md (US1–US6, FR-001–FR-024),
research.md (R1–R15), data-model.md, contracts/os-simple-tenant-usage.md (C1–C6), quickstart.md
**Branch**: `bugfix/667` (based on `b776fa8`) · **Ticket**: cobaltcore-dev/cloud-storage#667

**Tests**: required. Constitution Article III is non-negotiable, and FR-023 names the tests. The test
strategy is approved by the user first (T008). Each story phase then writes its tests — the database
tests and, for US2 and US3, a gophercloud contract test — and records them failing on **both**
backends before its implementation task:
- PostgreSQL: `make db-up`, then
  `LIGHTSTACK_TEST_DB_URL='postgres://lightstack:secret@localhost:5432/lightstack?sslmode=disable'`
- SQLite: `LIGHTSTACK_TEST_DB_URL='sqlite:///tmp/ls-test/t.db'`

**Story order**: US2 (paging) is the MVP. US1 (Horizon) holds once US2 does, and its vCPU-hours
check needs US3, so US1 is verified after US3. US4–US6 pin behaviour on top of the reader and query
that US2 and US3 build. Most production work is in one file, `internal/nova/tenant_usage.go`, so
implementation tasks run in sequence. Test files are separate per story, so test tasks marked [P]
can be written in parallel.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: parallel-safe: different files, no dependency on an incomplete task
- **[Story]**: US1–US6 from spec.md

## Conventions for every test task

- Package `nova` (`internal/nova`). Each test calls `requireDB(t)`. Requests go through
  `newNovaTestRouter()` and `doReq(r, method, path, body, headers)`. `testAuthHdr(project,
  seededUserID)` gives the admin role; `memberHdr()` gives a member of `seededProjectID`.
- Fixtures live in fresh projects (`createTestProject(t, uuid.NewString(), …)`). The `t.Cleanup` that
  deletes the project also deletes its `deleted_instances` rows, which have no foreign key.
- Every usage request names an explicit window that lies wholly in the past, except where a task
  says otherwise. Times are UTC and use upstream's format `2006-01-02T15:04:05`, so hours are exact
  (research R15).
- Every assertion message names the request and the body, as `TestTenantUsageTotals` does today.

---

## Phase 1: Setup

- [X] T001 Baseline on `b776fa8`: run `go test ./internal/nova/ ./internal/database/ -count=1` on both backends, then `go test ./test/contract/nova/ -run TenantUsage -count=1` against a running compose stack. Record any failures that already exist under *Notes* in this file, so later runs can tell old failures from new ones.
- [X] T002 Create the empty fragment pair with `make migration-fragment TICKET=667 NAME=deleted-instances`. Rename the two files to a pair of pairs under the same stem: `migrations/next/<UTC>-667-deleted-instances.postgres.up.sql`, `.postgres.down.sql`, `.sqlite.up.sql` and `.sqlite.down.sql`. The README's rule for `CREATE TABLE` requires that (research R4).

---

## Phase 2: Foundational

**Purpose**: the schema, the version gates and the shared test fixtures. Every story needs them. None
of them changes behaviour, so none needs a RED of its own.

- [X] T003 Write `migrations/next/<UTC>-667-deleted-instances.postgres.up.sql`: `CREATE TABLE deleted_instances (id uuid PRIMARY KEY, project_id uuid NOT NULL, name varchar(255) NOT NULL, flavor_name varchar(255), vcpus integer, memory_mb integer, local_gb integer, launched_at timestamp, terminated_at timestamp NOT NULL)`, with **no** foreign key (spec Q8). Add `CREATE INDEX idx_deleted_instances_terminated_at ON deleted_instances (terminated_at)` and `CREATE INDEX idx_deleted_instances_project_id ON deleted_instances (project_id, id)`. The down file is `DROP TABLE deleted_instances;`. Use `timestamp`, not `timestamptz`, because the table is compared with `instances.launched_at` (research R4, R6).
- [X] T004 Write `migrations/next/<UTC>-667-deleted-instances.sqlite.up.sql` the way the baseline generator renders a table (copy the shape of `instances` in `migrations/001_baseline.sqlite.up.sql`): `STRICT`, `TEXT` ids and timestamps, `name`/`flavor_name` as `TEXT` with `CHECK (length(…) <= 255)`, `INTEGER` figures, and the same two indexes. The down file is `DROP TABLE deleted_instances;`.
- [X] T005 Verify the migration up **and down** on both backends (constitution, Before Merge):
  - `go test ./internal/database/ -run
    'TestFragmentsApplyInOrder|TestSchemaParity|TestSQLConstructs|TestValidateMigrations|TestSQLiteMigrationsGoDownThroughTheBaseline'
    -count=1` on both backends. `TestSchemaParity` introspects both schemas, so no table list needs editing; the SQLite
    down test rolls the open migration back.
  - PostgreSQL down, on a scratch database: `docker exec lightstack-postgres createdb -U lightstack ls667down`, then
    with `LIGHTSTACK_DB_URL='postgres://lightstack:secret@localhost:5432/ls667down?sslmode=disable'` run
    `lightstack-migrate up -migrations migrations`, `echo yes | lightstack-migrate down -migrations migrations` (the
    command first, its flags after it; run from `bash`, since zsh does not word-split a command held in a variable), and
    `up` again; each must succeed and `deleted_instances` must be gone after `down`. Then `docker exec
    lightstack-postgres dropdb -U lightstack ls667down`.
- [X] T006 [P] In `internal/nova/microversion.go`, add `microversionUsagePaging = microversion{2, 40}` and `microversionStrictQuery = microversion{2, 75}` beside `microversionCreateImageID`, each with a one-line comment naming the upstream behaviour it gates (research R1).
- [X] T007 [P] Create `internal/nova/tenant_usage_fixtures_test.go` with the shared fixtures:
  - `usageWindow` (a fixed `base := time.Now().UTC().Truncate(time.Hour).Add(-72 * time.Hour)`) and `fmtUsageTime(t
    time.Time) string` → `2006-01-02T15:04:05`.
  - `insertUsageInstance(t, project, name, status string, flavor *string, launched *time.Time) string`, which inserts
    into `instances` with `seededUserID` and returns the id.
  - `insertDeletedInstance(t, project, name string, flavorName *string, vcpus, memMB, localGB *int, launched *time.Time,
    terminated time.Time) string`, which inserts into `deleted_instances` and registers a `t.Cleanup` deleting the row.
  - `usageGet(t, r, path, version string, headers map[string]string) (int, map[string]any)`, which adds
    `OpenStack-API-Version: compute <version>` and decodes the body.
  - `followUsage(t, r, firstPath, version, linksKey string, headers) (pages []map[string]any, requests int)`, which
    follows `…_links[0].href` (path and query only) until a page has no link, with a stop after 10 000 requests so a
    looping server fails the test instead of hanging it.
  - `serverIDs(entry map[string]any) []string`.
  - Add the constant `usageFlavorTiny = "00000000-0000-0000-0000-000000000010"` (the seeded `m1.tiny`, 1 vCPU / 512 MB /
    1 GB), replacing the local `tiny` in `tenant_usage_db_test.go`. Move `ptr` here from `tenant_usage_db_test.go`.

- [X] T008 Test-strategy approval (constitution, Test-First step 2): present FR-023's test list — the database tests of every story phase, the two contract tests and the Horizon red/green pass — with what each asserts, to the user. No RED step starts before the user approves; record the approval (date, any changes) under *Notes*.

**Checkpoint**: `go vet ./internal/nova/`, T005 green on both backends, and the test strategy approved.

---

## Phase 3: User Story 2 — A client pages through the usage report (P1) 🎯 MVP

**Goal**: from 2.40, both reports order by `(project_id, id)`, honour `limit` (default 1000, cap 1000,
`0` allowed), start after a marker (live instances, then `deleted_instances`, in any project) and
carry a `next` link on a full page. Totals are page-local (FR-001–FR-008, contract C2, C3).
**Independent test**: `go test ./internal/nova/ -run TestTenantUsagePaging -count=1 -v` on both
backends. Show with N instances at `limit=1` takes N+1 requests, and the page totals add up.

### Tests (RED first)

- [X] T009 [P] [US2] In `internal/nova/tenant_usage_paging_db_test.go`, add `TestTenantUsagePagingShow`. The fixture is a project with 3 instances launched inside the window. Subtests:
  - `followUsage` at `limit=1` takes exactly 4 requests, returns each id once in ascending order, and the last page has
    no instances.
  - Every full page has `tenant_usage_links[0].rel == "next"`, and its href keeps `start`, `end` and `limit` and sets
    `marker` to the page's last `instance_id`.
  - Summing the pages' `total_hours`/`total_vcpus_usage`/`total_memory_mb_usage`/`total_local_gb_usage` equals the
    unpaged request within 1e-6.
  - A marker on the last id returns no instances.
  - `limit=2` gives one link, then a short page with no link.
  - No `limit` gives all 3 and no link.
  - `limit=5000` gives all 3 and no link.
  - `limit=0` gives no instances and no link.
- [X] T010 [P] [US2] In `internal/nova/tenant_usage_paging_marker_db_test.go`, add `TestTenantUsagePagingMarkers`:
  - A marker naming an id that is only in `deleted_instances` (`insertDeletedInstance`) continues after its position.
  - A marker naming an instance of another project `R` on project `P`'s report gives `P`'s first page when `R < P` and
    an empty page when `R > P`. Create both orders by generating project ids until each holds.
  - A marker naming an instance outside the window is accepted.
- [X] T011 [P] [US2] In `internal/nova/tenant_usage_paging_index_db_test.go`, add `TestTenantUsagePagingIndex`, as admin. Two fresh projects `P < Q` (sorted ids): `P` with 2 instances, `Q` with 1. Follow `/v2.1/os-simple-tenant-usage?start=…&end=…&detailed=1&limit=1` with `tenant_usages_links`. Collect only the entries for `P` and `Q` and assert:
  - every id of theirs appears exactly once, in `(project, id)` order;
  - `P` appears on two pages, each entry totalling its one instance;
  - every page but the last carries a link.

  Do not assert a request count, because other packages' rows are in the index (research R15).
- [X] T012 [P] [US2] In `test/contract/nova/tenant_usage_test.go`, add `TestNovaTenantUsagePaging_Contract`: create two servers, set `client.Microversion = "2.40"`, page show with gophercloud (`usage.SingleTenant(client, projectID, usage.SingleTenantOpts{Start, End, Limit: 1}).AllPages()`) and the index with `usage.AllTenants(client, usage.AllTenantsOpts{Detailed: true, Start, End, Limit: 1})`; assert each server created by the test appears exactly once. Windows are sent as `2006-01-02T15:04:05`.
- [X] T013 [US2] Run T009–T011 on both backends, and T012 against a compose stack built from `b776fa8`; record them failing under *Notes*: no links, every instance on every page, and the marker ignored.

### Implementation

- [X] T014 [US2] In `internal/nova/tenant_usage.go`, add the `usageRequest` struct (`start`, `end time.Time`; `paged bool`; `limit int`; `after *[2]string`; `detailed bool`) and `readUsageRequest(c *gin.Context, index bool) (usageRequest, *common.OpenStackError)`. For now it reads only `limit` and `marker`; T024 adds the window, and T033 the strict-key check. `limit`: at 2.40 or later (`requestedMicroversion(c).atLeast(microversionUsagePaging)`), absent → 1000, digits only or `400` `Invalid input for query parameters limit. Value: <v>. '<v>' does not match '^[0-9]*$'`, capped at the constant `usageMaxLimit = 1000`. Below 2.40, the limit is 1000. `marker` (2.40 or later): `uuid.Parse`, else `400` `Marker <marker> could not be found.`. Then `SELECT project_id, id FROM instances WHERE id = $1`, then the same against `deleted_instances`, else the same `400`. Any other database error is a `500` (research R2, R3).
- [X] T015 [US2] In `internal/nova/tenant_usage.go`, add `usageQuery(req usageRequest, project string) (string, []any)`. It builds the query over live instances for now, as research R8's first `UNION` branch, plus the optional `i.project_id = $n`, the keyset `(i.project_id, i.id) > ($n, $n+1)`, `ORDER BY i.project_id, i.id` and `LIMIT $n`, numbering placeholders itself. T025 adds the deleted branch and the window. Remove `ListTenantUsage`'s `ORDER BY i.project_id`.
- [X] T016 [US2] Change `sumUsage` in `internal/nova/tenant_usage.go` to also return the row count and the last row's id. Add `usageNextLink(c *gin.Context, lastID string) []gin.H`: `common.BaseURL(c, 8774) + c.Request.URL.Path + "?" + q.Encode()`, where `q` is the request's query with `marker` set. In `GetTenantUsage` and `ListTenantUsage`, call `readUsageRequest` after the authorization step, run `usageQuery`, and attach `tenant_usage_links` / `tenant_usages_links` when `req.paged && req.limit > 0 && rows == req.limit` (research R12).
- [X] T017 [US2] Run T009–T011 green on both backends and T012 green against a stack rebuilt with the change; `TestTenantUsageConfidentiality` and `TestTenantUsageReadError` stay green.

**Checkpoint**: the paging loop ends. Horizon's Overview loads at this point (US1, apart from its vCPU-hours check).

---

## Phase 4: User Story 3 — The figures mean what upstream says they mean (P1)

**Goal**: the window (`start`/`end`), deleted instances in it, hours inside it, hour-weighted totals,
flavor name, launch time, VM state / `terminated`, `{}` for an empty show, and the deleted-instance
record written on delete and swept with the action records (FR-010–FR-018, contract C1, C5).
**Independent test**: `go test ./internal/nova/ -run
'TestTenantUsage(Figures|EmptyShow|DefaultWindow|StateMap)|TestDeletedInstance|TestReclaimDeletedInstances' -count=1 -v`
on both backends.

### Tests (RED first)

- [X] T018 [P] [US3] Rewrite `TestTenantUsageTotals` in `internal/nova/tenant_usage_db_test.go` as `TestTenantUsageFigures`. It uses contract C1's fixture on `m1.tiny`, in a window `base..base+10h`:
  - `a` launched at base−2h and still `ACTIVE`;
  - `b` deleted, a `deleted_instances` row (`m1.tiny`, 1/512/1) launched at base+4h and terminated at base+6h;
  - `c` launched at base+8h and `SHUTOFF`;
  - `d` never launched and `ERROR`;
  - `e` launched at base+11h.

  Assert, on show and in the index entry for the project:
  - hours a=10, b=2, c=2; d and e are absent;
  - `total_hours` 14, `total_vcpus_usage` 14, `total_memory_mb_usage` 7168, `total_local_gb_usage` 14;
  - `flavor` `"m1.tiny"`;
  - `started_at` is the launch time and `ended_at` is null for a and c, b's termination for b;
  - `state` is `active`/`terminated`/`stopped`;
  - `uptime` is 7200 for b;
  - the entry's `start`/`stop` are the window.

  Also: an instance without a flavor is listed with `flavor` `""`, figures 0, its hours counted and its resource-hours
  0. `end` in the future gives a `stop` no later than the time of the request.
- [X] T019 [P] [US3] In `internal/nova/tenant_usage_window_db_test.go`, add three tests:
  - `TestTenantUsageEmptyShow`: a project with no instance in the window answers exactly `{"tenant_usage":{}}`, at 2.1
    and at 2.90.
  - `TestTenantUsageDefaultWindow`: no `start` and no `end` is not refused, and lists a running instance.
  - `TestTenantUsageStateMap`: a table test of research R10's map through the report: each status in the map, a
    task-derived one, and an unmapped one, which comes back in lower case.
- [X] T020 [P] [US3] In `internal/nova/tenant_usage_deleted_db_test.go`, add three tests:
  - `TestDeletedInstanceRecord`: create a server with `createTestServer(t, r, project, body)`
    (`internal/nova/network_fixture_test.go:77`) on the stub-mode test router, which sets `launched_at`
    (`internal/nova/handlers.go:1565`), then `DELETE /v2.1/servers/{id}`. Exactly one `deleted_instances` row exists
    with its project, name, flavor name and figures, `launched_at` and a `terminated_at` within the test's interval, and
    the instance is gone. A report over a window covering the run lists it as `terminated`.
  - `TestDeletedInstanceOutlivesProject`: delete the project row; the record stays, and the admin index still lists the
    project's usage.
  - `TestReclaimDeletedInstances`, in `internal/nova/retention_test.go` beside its siblings: `NewStateReconciler(svc,
    time.Minute).WithActionRetention(time.Hour).reclaimActionHistory(ctx)` removes a record terminated two hours ago and
    keeps one terminated a minute ago. With retention 0, it removes nothing.
- [X] T021 [US3] Fix the "admin may name any project" subtest of `TestTenantUsageConfidentiality` in `internal/nova/operator_surfaces_test.go:499`: give `authzProjectB` a launched instance (`insertUsageInstance`) and request it with an explicit window covering its launch, so the `200` body still describes B (research R14).

- [X] T022 [P] [US3] In `test/contract/nova/tenant_usage_test.go`, change the two existing tests to send the window as `2006-01-02T15:04:05` (not `time.RFC3339`), and add `TestNovaTenantUsageWindow_Contract`: a window sent with `Z` answers `400`; a server created and then deleted inside the window is listed with `state` `terminated`, `flavor` a string, and `total_vcpus_usage` equal to `vcpus × hours` summed over the entries.
- [X] T023 [US3] Run T018–T021 on both backends, and T022 against a compose stack built from `b776fa8`; record them failing under *Notes*.

### Implementation

- [X] T024 [US3] In `readUsageRequest` (`internal/nova/tenant_usage.go`), add the window at every version (research R7). Take the first value of `start`/`end`, treating an empty value as absent. Pattern-check against `^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}$`, `^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{1,6}$` and `^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}\.\d{1,6}$`, then parse as UTC. A failure is `400` `Invalid datetime string: Datetime is in invalid format`. Defaults: `start` = one clock reading, `end` = a later one. `start` not before `end` is `400` `Invalid start time. The start time cannot occur after the end time.`. After that check, lower `end` to now.
- [X] T025 [US3] Extend `usageQuery` to research R8's full `UNION ALL`:
  - live: `launched_at IS NOT NULL AND launched_at < $end`;
  - deleted: also `terminated_at > $start`;
  - the project predicate in both branches; the keyset and order on the outer query.

  Give the `NULL` columns casts that PostgreSQL needs and SQLite translates. Check with `TestSQLConstructs`.
- [X] T026 [US3] Reshape `sumUsage`/`entry` in `internal/nova/tenant_usage.go` around research R9:
  - scan the union's columns; `hours = min(end, terminated) − max(start, launched)`, against one clock reading;
  - totals weighted by hours;
  - `flavor` is the name or `""`; `local_gb` is the disk; figures 0 without a flavor;
  - `started_at`/`ended_at`/`uptime` from the launch and termination times;
  - `state` is `terminated` or `vmStateFor(status)`, a map literal per research R10, falling back to `strings.ToLower`;
  - the entry's `start`/`stop` come from the window.

  `GetTenantUsage` answers `{"tenant_usage": {}}` when there are no rows. Index keeps `{"tenant_usages": []}`.
- [X] T027 [US3] In `deleteServerRecords` (`internal/nova/handlers.go`, immediately before `DELETE FROM instances`), run `INSERT INTO deleted_instances (id, project_id, name, flavor_name, vcpus, memory_mb, local_gb, launched_at, terminated_at) SELECT i.id, i.project_id, i.name, f.name, f.vcpus, f.ram_mb, f.disk_gb, i.launched_at, $2 FROM instances i LEFT JOIN flavors f ON f.id = i.flavor_id WHERE i.id = $1` with `time.Now()`. Wrap any error as `fmt.Errorf("record deleted instance: %w", err)`. Extend the function's doc comment by one line (research R4).
- [X] T028 [US3] In `reclaimActionHistory` (`internal/nova/state_reconciler.go`), after the action-record delete, run `DELETE FROM deleted_instances WHERE terminated_at < $1` with the same cutoff. Log as the action records are logged ("deleted-instance records reclaimed"). Extend the doc comment (research R5).
- [X] T029 [US3] Run T018–T021 green on both backends and T022 against a rebuilt stack, then US2's T009–T011 and T012 again.

**Checkpoint**: the figures match upstream; deleted instances are reported for the retention period.

---

## Phase 5: User Story 1 — The Overview loads (P1)

**Goal**: Horizon's Project and Admin Overview render with instances present, with a finite number of
usage requests per view and correct vCPU-hours (FR-024, SC-001, SC-002).
**Independent test**: quickstart §4.

- [X] T030 [US1] On the stub-mode compose stack (`docker compose -f deployments/docker-compose-horizon.yml up -d --build`), first build a binary **without** this change. Create two servers, open Project → Overview, and record in *Notes* that the page does not finish and the count of `"path":"/v2.1/os-simple-tenant-usage` lines in `docker logs lightstack` keeps rising. That is the RED.
- [X] T031 [US1] Rebuild with the change, then run quickstart §3 and §4. Both Overviews render. One view adds exactly 2 usage requests per report. The Usage Summary's "VCPU Hours" equals `total_vcpus_usage` from `curl` for the same window. Record the counts and a screenshot reference in *Notes*.

---

## Phase 6: User Story 4 — Requests are checked as upstream checks them (P2)

**Goal**: every malformed or unresolvable parameter answers `400` with upstream's message, and unknown
parameters are refused from 2.75 (FR-003, FR-005, FR-010, FR-020, contract C4).
**Independent test**: `go test ./internal/nova/ -run TestTenantUsageRefusals -count=1 -v` on both
backends.

- [X] T032 [P] [US4] In `internal/nova/tenant_usage_request_db_test.go`, add `TestTenantUsageRefusals`, a table over show and index (admin) with exact status codes and messages from contract C4:
  - a random-UUID marker; `marker=not-a-uuid`; `limit=-1`; `limit=abc`;
  - `start` with `Z`; `start` with an offset; 7 fractional digits; `start` equal to `end`; `start` after `end`;
  - `foo=1` at 2.75 and at 2.90 (both `400`, `('foo' was unexpected)`); `foo=1&bar=2` at 2.75 (`('bar', 'foo' were
    unexpected)`);
  - `detailed=1` on show at 2.75 is refused, but accepted on index;
  - `foo=1` at 2.74 succeeds; `limit=-1` at 2.39 succeeds.

  Assert that no refused response carries `tenant_usage`/`tenant_usages`. Run it and record the strict-query rows
  failing under *Notes*. The rest already passes from T014/T024 and pins those messages.
- [X] T033 [US4] In `readUsageRequest` (`internal/nova/tenant_usage.go`), add the first check, at 2.75 or later (`microversionStrictQuery`): reject every key of `c.Request.URL.Query()` outside {`start`, `end`, `limit`, `marker`} (plus `detailed` when `index`) with `400` `Additional properties are not allowed (<sorted repr list> was|were unexpected)`. Use Python's repr quoting, `'name'` (research R11).
- [X] T034 [US4] Run T032 green on both backends.

---

## Phase 7: User Story 5 — The every-project report lists instances only on request (P3)

**Goal**: index entries carry `server_usages` only with `detailed=1`. Show always does. Links do not
depend on it (FR-019, contract C3).
**Independent test**: `go test ./internal/nova/ -run TestTenantUsageDetailed -count=1 -v`.

- [X] T035 [P] [US5] In `internal/nova/tenant_usage_detailed_db_test.go`, add `TestTenantUsageDetailed`:
  - for the test's project in the index, no `detailed`, `detailed=0` and `detailed=true` give no `server_usages` key and
    unchanged totals;
  - `detailed=1` gives the key;
  - at `limit=1` without `detailed`, the full page still has a link whose `marker` is the page's last instance;
  - show has `server_usages` without `detailed`.

  Run it and record it failing under *Notes*.
- [X] T036 [US5] In `internal/nova/tenant_usage.go`, set `usageRequest.detailed` from the first `detailed` value `== "1"`. `entry` omits `server_usages` on index unless detailed. The link keeps using the last row id from `sumUsage`. Run T035 green on both backends.

---

## Phase 8: User Story 6 — Older clients keep the unpaged report (P3)

**Goal**: below 2.40, `limit`/`marker` are ignored, there is no link, and at most 1000 instances come
back in order. The window and figures still apply (FR-009, contract C6).
**Independent test**: `go test ./internal/nova/ -run TestTenantUsageBelow240 -count=1 -v`.

- [X] T037 [P] [US6] In `internal/nova/tenant_usage_legacy_db_test.go`, add `TestTenantUsageBelow240`:
  - at `compute 2.39`, a project with 3 instances and `limit=1&marker=<first id>` returns all 3, with no
    `tenant_usage_links` key;
  - an unknown marker is not refused;
  - the figures match T018's rules for the same fixture;
  - in a subtest, 1001 instances in one project (a single multi-row `INSERT`) return exactly the first 1000 ids in
    order.

  This pins T014's below-2.40 branch; record whether any row failed before T014 under *Notes*.
- [X] T038 [US6] Run T037 green on both backends; fix `readUsageRequest` if any row fails.

---

## Phase 9: Polish and gates

- [X] T039 [P] `docs/UPGRADING.md`: one entry stating that the usage reports now follow upstream:
  - paging from 2.40;
  - the window honoured and deleted instances kept for `instance_action_retention`;
  - totals in resource-hours, `flavor` the name, `started_at` the launch time, `state` the VM state;
  - `{}` for an empty show, `detailed` on index, unknown parameters refused from 2.75;
  - window values with `Z` or an offset refused;
  - instances deleted before the upgrade are not reported.

  No compatibility flag; this follows the no-shims rule.
- [X] T040 [P] `docs/compatibility/HORIZON_COMPATIBILITY_REPORT.md`: record that Project and Admin Overview load with instances present and show upstream's figures (#667), with the T031 counts.
- [X] T041 [P] `CLAUDE.md` Database Schema: `77 tables` → `78 tables`, and add a **deleted_instances** line under *Key tables* (what it holds, written on delete, swept with the action records). Check the count against `TestSchemaParity` output, not by hand.
- [X] T042 Gates on both backends: `go vet ./...`, `make lint`, `make test`. Run `go test ./internal/... -p 1 -count=1` if a seeded-project test flakes. Run `bash test/cli/bin/run.sh --force-compose` for `osc usage list`, and `bash test/horizon_compat_test.sh` against the compose stack (constitution, Backwards Compatibility). Record the results under *Notes*.
- [X] T043 Walk quickstart §1–§6 end to end, the retention check (§6) included, and record the results under *Notes*.
- [X] T044 Update the `## Checklist` comment on cobaltcore-dev/cloud-storage#667 in place, keeping any ticked items, to match this scope: the acceptance criteria from the ticket plus the clarified scope (the eight differences, the deleted-instance table, the stub-compose Horizon pass, every-project marker lookup).
- [X] T045 Draft a follow-up ticket for the project-deletion bypass (spec Out of Scope): deleting a project cascades its instances away with no deleted-instance record, no action record and no teardown. Hand the draft to the user; do not file it.

---

## Phase 10: User Story 7 — Deleting a project leaves its resources, as upstream (P2)

**Goal**: a project's deletion removes the project, its role assignments and credentials, and leaves
every service's resources with their project id; the migrator runs a SQLite fragment with foreign keys
off (FR-025–FR-030, plan D9–D11, research R16–R19).
**Independent test**: `go test ./internal/keystone/ ./internal/database/ -run
'TestDeleteProjectKeepsResources|TestFragmentForeignKeysOff' -count=1 -v` on both backends.

### Approval

- [X] T046 [US7] Present the US7 test strategy (T047–T050) to the user; no RED step of this phase before approval. Record it under *Notes*.

### Tests (RED first)

- [X] T047 [P] [US7] In `internal/database/migrate_fragments_notx_test.go`, add `TestFragmentForeignKeysOff`, on SQLite:
  - a demo `.sqlite` fragment starting with `-- lightstack:foreign-keys-off` that rebuilds a referenced table: applied,
    the referencing rows survive (with foreign keys on they would be cascaded away), rolled back, applied again;
  - a fragment whose rebuild leaves a dangling reference: refused, nothing committed;
  - `Freeze` writes a SQLite release file whose first line is the marker, above its header and checksum, and that
    `verifyUp` accepts;
  - the marker on a `.postgres` fragment, or on a fragment's second line: refused, naming the file.
- [X] T048 [P] [US7] In `internal/keystone/delete_project_test.go`, add `TestDeleteProjectKeepsResources`. A fresh project gets one row of each FR-026 kind (server, server group, network, subnet, port, router, floating IP, port forwarding, security group, subnet pool, address scope, volume, snapshot, volume group, private image, quota), plus a role assignment and an EC2 credential. `DELETE /v3/projects/{id}` as admin → `204`; then:
  - every FR-026 row still exists with the project id, the image's owner included;
  - the role assignment and the credential are gone.
- [X] T049 [P] [US7] In `internal/nova/tenant_usage_deleted_db_test.go`, add `TestDeletedProjectServer`: a project with a server created through the API is deleted through the database the way Keystone does it (`DELETE FROM projects`). Then:
  - the admin every-project report still lists the server's usage;
  - `DELETE /v2.1/servers/{id}` as admin answers `204`, writes the deleted-instance record and removes the server's
    ports.
- [X] T050 [P] [US7] In `internal/neutron/project_delete_test.go`, add `TestProjectDeleteKeepsOtherProjectsPorts`: project A owns a shared network; project B has a port on it with a floating IP. After A is deleted, B's port and floating IP remain, and an admin `GET /v2.0/networks/{id}` still answers `200`.
- [X] T051 [US7] Run T047–T050 on both backends and record them failing under *Notes*.

### Implementation

- [X] T052 [US7] `internal/database/migrate_fragments.go` and `internal/database/migration_body.go`: plan D10. A `.sqlite` fragment may start with the marker; assembly and `Freeze` put it on the SQLite file's first line and keep it out of the checksummed body; the header readers skip it; it is refused elsewhere. Update the migrations README section "Writing a schema change: a fragment" (the paragraph that says a fragment cannot use the marker).
- [X] T053 [US7] `internal/database/dbtest`: `DeleteProject(ctx, db, id)` deleting the project's rows from the 16 tables, `deleted_instances` and `instance_actions`, children first, then the project (research R19). Move all 42 `DELETE FROM projects` cleanups in tests onto it (`grep -rn "DELETE FROM projects" --include='*_test.go'`); rewrite any test that asserts today's cascade.
- [X] T054 [US7] `make migration-fragment TICKET=667 NAME=project-delete-keeps-resources`, renamed to a `.postgres`/`.sqlite` pair of pairs. PostgreSQL: drop the 16 constraints; down re-adds them (`SET NULL` for `images`). SQLite: generated from `migrations/001_baseline.sqlite.up.sql` (plan D9): the marker line, then each of the 16 tables rebuilt without its `projects` reference and its indexes recreated; down the reverse.
- [X] T055 [US7] Run T047–T050 green on both backends; `TestSchemaParity`, `TestFragmentsApplyInOrder`, `TestSQLConstructs` green; PostgreSQL up/down/up on a scratch database as in T005, and down refused while a deleted project's server exists.

### Polish for US7

- [X] T056 [P] `docs/UPGRADING.md`: "Deleting a project keeps its resources", with how an administrator finds and deletes them, and that rolling back the release is refused while such resources exist.
- [X] T057 [P] `docs/compatibility/HORIZON_COMPATIBILITY_REPORT.md`: Identity → Projects → Delete Project now leaves the project's resources (admin panels list them).
- [X] T058 Gates again: `go vet ./...`, `make lint`, unit suite on both backends, every contract package in the namespace (T042's method); quickstart §3 rerun; `HOST_TESTING.md` gains a step for US7 and is run end to end.
- [X] T059 Update the `## Checklist` comment on #667 for User Story 7; delete the follow-up ticket draft (`/tmp/cl667/followup-ticket.md`), now part of this feature.

---

## Phase 11: Branch review fixes (`2026-12-08-review.md`)

**Goal**: every finding of the branch review fixed. Three of them (SRC-1, SRC-2, SRC-4) are US7's
fallout: dropping the foreign keys to `projects` removed a guard three code paths relied on.

### Tests (RED first)

- [X] T060 Write the failing tests and see them fail on SQLite: `TestTokenOfAGoneProjectIsRefused`
  (`internal/keystone/delete_project_test.go`), `TestDeletedProjectStorageIsDeletableByAdmin`
  (`internal/cinder/project_delete_test.go`), `TestDeletedProjectComputeIsDeletableByAdmin`
  (`internal/nova/project_delete_test.go`), the show case of `TestDeletedProjectServer`, the restored
  floating IP in `TestUndoPathsPutTheRecordBack`, the precedence cases of `TestTenantUsageRefusals`, and
  the trailing-whitespace marker in `TestFragmentForeignKeysOff`. `TestDeletedInstanceEndingAfterTheWindow`
  covers an existing branch (SRC-5) and passes from the start.

### Implementation

- [X] T061 SRC-1: `internal/keystone/auth.go` `requireLiveProject` — a token whose project is gone or
  disabled answers `401` (FR-031); the two RGW-compatibility tests that pinned a `200` without a project
  now expect `401`.
- [X] T062 SRC-2: `common.OwnerOrAdmin` (moved from Neutron's `ownerOrAdmin`) on the Cinder volume,
  snapshot and group deletes and the Nova server-group delete; `DELETE /v2.1/os-quota-sets/{id}`
  (`nova.DeleteQuotaSet`, administrators, `202`). FR-027's other half, found while fixing it: the
  snapshot and group listings take `all_tenants` through the volume listings' scope (`listScope`), and
  the server-group listing `all_projects`, administrators only, as upstream's.
- [X] T063 SRC-3: `common.TargetProjectAllowGone` for the usage show and the quota delete; the
  confidentiality test's unknown id now expects upstream's `{}`.
- [X] T064 SRC-4: `internal/neutron/floatingip.go` restores a floating IP whose project is gone.
- [X] T065 SRC-6, SRC-10, SRC-11, SRC-13, SRC-14: `internal/nova/tenant_usage.go` — one filter on
  the union, `checkUsageQuery` before the policy, `serveUsage` and `usagePage.body` shared by show and
  index, `readPaging`, `parseUsageTime`, `usageRow` with `hours` and `serverUsage`, comments corrected.
- [X] T066 SRC-7: `reclaimDeletedInstances`, a third sweep of `sweepAll`.
- [X] T067 SRC-8, SRC-12: fragments read once with their marker taken off by
  `hasForeignKeysOffMarker`'s reading (`loadFragment`, `readFragmentSQL`); `openMigration.render`.
- [X] T068 SRC-9, SRC-16: `dbtest.DeleteProject(t, …)` reports failures; the `dbtest` import in the
  module group of 23 files; `newestMigration` once per test.
- [X] T069 SRC-15: one UTC clock for `launched_at` and `updated_at`.
- [X] T070 MD-1, MD-2: `docs/UPGRADING.md`, spec FR-027 and FR-031, contract, plan D2, research,
  `CLAUDE.md`, `HOST_TESTING.md` 2.10 deleting through the APIs; prose reflowed to 120 characters.
- [X] T071 Gates: `gofmt`, `go vet`, `make lint`, unit suite on both backends, every contract package
  in the namespace, `HOST_TESTING.md` end to end.
- [X] T072 Update the `## Checklist` comment on #667.

---

## Dependencies

```text
T001 ─▶ T002 ─▶ T003, T004 ─▶ T005 ─┐
                      T006 [P] ─────┼─▶ T008 (approval) ─▶ Phase 3 (US2) ─▶ Phase 4 (US3) ─▶ Phase 5 (US1)
                      T007 [P] ─────┘                         │
                                                              ├─▶ Phase 6 (US4)
                                                              ├─▶ Phase 7 (US5)
                                                              └─▶ Phase 8 (US6)
Phases 3–8 ─▶ Phase 9 ─▶ Phase 10 (US7: T046 approval ─▶ T047–T050 ─▶ T051 RED ─▶ T052–T054 ─▶ T055 GREEN ─▶ T056–T059)
```

- US2 needs the schema (T003–T005) for its marker lookup against `deleted_instances`.
- US3 extends US2's reader, query and `sumUsage`. US1's vCPU-hours check needs US3.
- US4, US5 and US6 each need US3's reader (the window) and query. They touch disjoint test files and
  small, separate parts of `tenant_usage.go`, so they can follow in any order, one at a time.
- No RED step before T008. Within a phase: tests (database and contract) → recorded RED →
  implementation → green.

## Parallel examples

- Phase 2: T006 (`microversion.go`) and T007 (`tenant_usage_fixtures_test.go`) while T003–T005 settle
  the migration.
- Phase 3: T009, T010, T011, T012 in parallel (four files).
- Phase 4: T018, T019, T020, T022 in parallel (four files); T021 edits a fifth.
- After Phase 4: T032, T035, T037 (three test files) in parallel. Their implementation tasks T033,
  T036, T038 in sequence (one production file).
- Phase 9: the three docs tasks in parallel.

## Implementation strategy

1. **MVP = Phases 1–3 (US2)**: the loop ends; Horizon's Overview loads. This is the defect the ticket
   reports.
2. **Phase 4 (US3)** next: the figures become right. It brings the schema's purpose and the
   biggest test rewrite.
3. **Phase 5 (US1)** verifies both in Horizon.
4. **Phases 6–8** pin upstream's checks and shapes.
5. **Phase 9** gates, docs and the ticket.

Commit boundaries follow the phases. The user commits; nothing in this list commits.

## Notes

*(Baseline failures, RED and GREEN records, Horizon counts.)*

- **T001 baseline (2026-12-08, `b776fa8`, scratch clone `git clone --shared`)**: SQLite —
  `go test ./internal/nova/ ./internal/database/ -count=1` green (`TestTenantUsage*` ran, not
  skipped). PostgreSQL — the same, green. Contract baseline: taken with T013's stack built from `b776fa8`.
- **T002**: fragment `migrations/next/20261208055748-667-deleted-instances.{postgres,sqlite}.{up,down}.sql`.
- **T005 (SQLite half)**: `TestFragmentsApplyInOrder`, `TestValidateMigrations`,
  `TestSQLiteMigrationsGoDownThroughTheBaseline`, `TestSQLConstructs` green.
- **T005 (PostgreSQL half)**: the same tests plus `TestSchemaParity` green; on scratch database
  `ls667down`: `up` → `deleted_instances` exists, `down` → gone, `up` → exists; database dropped.
- **T008**: test strategy (every test of FR-023, as listed per story) approved by the user on
  2026-12-08, without changes.
- **T013 RED (2026-12-08)**: on both backends every US2 test fails (no links, every instance on every
  page, markers ignored; on SQLite even "no limit" fails, since show had no `ORDER BY`). Contract:
  against `b776fa8` in a private network namespace (`unshare -rn`, binary on a scratch SQLite file,
  one uploaded image — a real-mode Lightstack already holds the default ports on this host and must
  not be touched), page 1 of show and of the index holds 2 instances at `limit=1`.
- **T017 GREEN**: both backends green except two subtests that need US3's window: "the pages add up"
  (PostgreSQL: hours still run to now, so two reads differ by microseconds) and "a marker outside the
  window" (the late instance is still listed). They are re-checked at T029. Contract test green against
  a binary built from this tree. `TestTenantUsageConfidentiality`, `TestTenantUsageReadError` green.
- **T023 RED (2026-12-08)**: on both backends `TestTenantUsageFigures`, `…EmptyShow`, `…StateMap`,
  `TestDeletedInstanceRecord`, `…OutlivesProject` and `TestReclaimDeletedInstances` fail;
  `TestTenantUsageDefaultWindow` and `TestTenantUsageConfidentiality` (with B's new fixture) pass on
  today's code, as guards. Contract against `b776fa8`: a window with `Z` is accepted (want `400`); a
  server deleted inside the window is missing. The two existing contract tests now send upstream's
  format and pass on both.
- **Found while writing T020**: PostgreSQL stores Go's `time.Now()` (local) in a `timestamp` column as
  a local wall clock (pgx `discardTimeZone`), while the window and the database's `now()` defaults
  are UTC. On a non-UTC host (this one is CET) an instance launched within the last hour would sort
  into the future and drop out of reports. Fixed in T026–T028: every time the report compares is
  written and bound in UTC — the two `launched_at` writes, `terminated_at`, the lowered `end` and the
  sweep's cutoff. research.md R6 corrected.
- **T029 GREEN (2026-12-08)**: both backends green — every US2/US3 test, the two US2 subtests that
  waited for the window, `TestTenantUsageConfidentiality`, `TestTenantUsageReadError`,
  `TestActionHistoryRetention*`, `TestDeletingAServerKeepsItsActionHistory`; `TestSQLConstructs`
  green. Contract (namespaced, new binary): all four usage contract tests green. The existing show
  contract test now ends its window an hour ahead: an `end` truncated to the second could fall before
  the launch it was meant to cover. `REVERT_RESIZE` maps to `resized` (upstream derives it from a
  resized server), not `active` as research R10 first said.
- **T032 RED / T034 GREEN (2026-12-08)**: on both backends only the strict-query rows failed (2.75 and
  2.90 unknown parameters, two of them, `detailed` on show); every other row already passed and now
  pins the messages implemented in T014/T024. After T033 all rows pass on both backends.
- **T035 RED / T036 GREEN (2026-12-08)**: on both backends the index listed `server_usages` without
  `detailed=1` (and with `detailed=0`/`true`); green after T036.
- **T037/T038 (2026-12-08)**: green on both backends. The same test run against `b776fa8` (scratch
  clone, own SQLite file) fails every subtest: the marker case returns instances unordered, the 1001
  instances are not capped, and the totals differ between two reads (hours ran to now).
- **T042 gates (2026-12-08)**: `go vet ./...` clean; `make lint` 0 issues; the unit suite (the
  package set of `make test`) green on both backends, 21 packages each. Five tests in
  `internal/database` and `cmd/` assumed an empty `migrations/next/` and broke on this first-ever
  fragment, as any fragment would have broken them; fixed to follow the folder: `newestMigration`
  reads the view (open release migration included), `TestDatabaseState` compares with it, both
  baseline-equivalence tests migrate to the baseline only, `TestFreezeNeedsNoConfig` freezes a copy
  without the branch's fragments, `TestStatusNamesTheMigration` expects the open release migration
  when fragments exist. Against the new binary in a private network namespace (the host's real-mode
  Lightstack holds the default ports): every contract package green (shared, cinder, glance,
  keystone, neutron, nova); `test/cli/bin/run.sh --suite compute` 63 passed, 0 failed, 1 known
  failure (stub console 501, unrelated), `compute.usage.list` passed; `test/horizon_compat_test.sh`
  25/25 on both `b776fa8` and the new binary (with an image and a network seeded).
- **Stale binary (2026-12-08)**: the first namespaced runs of contract, CLI and Horizon-API checks used
  a binary built at T029, before T033/T036. All three were rerun on a rebuilt binary: every contract
  package green, `horizon_compat_test.sh` 25/25.
- **CLI `compute.usage.list` fails on the rebuilt binary**: OSC 10.4 (openstacksdk) sends
  `detailed=True`, and FR-019 lists instances only for `detailed=1` — as upstream's
  `_get_datetime_range` (`env.get('detailed', ['0'])[0] == '1'`) does, so against Flamingo Nova this
  OSC shows `Servers: null` too. The case asserts the old always-detailed behaviour. Open: decision
  with the user.
- **T043 quickstart walk**: §1/§2 (T042), §3 against the namespaced binary — all outputs as specified
  (3 instances with u3 `terminated`, flavor names, 4 requests for 3 instances at `limit=1`, the four
  `400`s, `200` at 2.74, `{}` for an empty window, index `[false]`/`[true]` without/with `detailed=1`,
  2.39 `[3,null]`); §5 (contract) green; §6 with `instance_action_retention: 20s` and
  `state_reconcile_interval: 5s`: `terminated` right after the delete, `{}` and an unknown marker
  after 35 s, "deleted-instance records reclaimed" logged. §4 (Horizon UI) open with T030/T031.
- **T045**: draft at `/tmp/cl667/followup-ticket.md`, handed to the user, not filed.
- **OSC `detailed=True` (decided by the user, 2026-12-08: option A)**: match upstream; the CLI case
  `compute.usage.list` (`test/cli/suites/compute.sh`) now reads the usage from `CPU Hours` instead of
  `Servers`. CLI compute suite: 63 passed, 0 failed, 1 known failure (stub console).
- **T044**: `## Checklist` on #667 rewritten in place for the clarified scope (no item had been
  ticked): https://github.com/cobaltcore-dev/cloud-storage/issues/667#issuecomment-7505986643
- **T030/T031 Horizon pass (2026-12-08)**: `deployments/docker-compose-horizon.yml` copied to an
  isolated stack (containers `ls667-*`, only Horizon published, on 8080; the host's real-mode
  Lightstack and the `make db-up` database keep their names and ports), two running m1.tiny instances
  seeded in `default`, pages driven with curl after a form login. **RED** (`b776fa8` image): Project →
  Overview did not finish in 30 s, 17,331 usage requests during the view and 6,405 in the 10 s after;
  Admin → Overview did not finish in 20 s, 14,227 and 8,645. **GREEN** (this tree's image): Project →
  Overview `200` in 2.9 s with 2 usage requests, Admin → Overview `200` in 0.35 s with 2, none after;
  the Usage Summary's vCPU-hours 3.02 and RAM-hours 1545.58 match the API's 3.03 / 1552 for the same
  window (read a minute later). The real-mode pass is the user's (#667 checklist).
- **T040**: compatibility report row 8 and finding F21.
- **T042/T043** complete: the CLI case decided (A), §4 done by T031.
- **T046**: US7 test strategy (T047–T050 as listed) approved by the user, 2026-12-08, without changes.
- **T051 RED (2026-12-08)**, both backends:
  - `TestFragmentForeignKeysOff`: every subtest fails. The marker is refused "on line 9", nothing is
    frozen with it, and a marked PostgreSQL fragment is accepted.
  - `TestDeleteProjectKeepsResources`: every resource of the deleted project is gone (images too on
    SQLite; on PostgreSQL `images` survived with its owner set to NULL).
  - `TestDeletedProjectServer`: the server's usage is gone from the every-project report.
  - `TestProjectDeleteKeepsOtherProjectsPorts`: the network, the subnet and the other project's port
    are gone; the admin `GET` of the network answers `404`.
  - `dbtest.DeleteProject` (the test half of T053) was written first, so the new tests clean up on
    either schema.
- **T052 (2026-12-08)**: the marker becomes the assembled or frozen SQLite migration's *header line*.
  A first draft placed it above the header; the existing `TestForeignKeysOffMarker*` tests showed the
  established shape is marker-as-header, so the draft was dropped (research R18 updated). Migrations
  README updated.
- **T053**: 27 test files moved onto `dbtest.DeleteProject`; four stale "cascades" comments corrected.
  Left as they are, on purpose:
  - `auth_rgw_compat_test.go:724` deletes its project mid-test;
  - the keystone identity fixtures' projects own no service rows;
  - `undo_coverage_test.go` injects a failing project delete;
  - the new US7 tests delete projects to prove FR-025–FR-028.
- **T054**: `migrations/next/20261208093034-667-project-delete-keeps-resources.{postgres,sqlite}.{up,down}.sql`,
  generated from the baseline by `/tmp/cl667/gen_fk_fragment.py`. PostgreSQL: 16 `DROP CONSTRAINT`s,
  down the baseline's own `ADD CONSTRAINT` lines. SQLite: marked, 16 table rebuilds; down restores the 16
  references.
- **T055 GREEN**: the four US7 tests green on both backends; `TestSchemaParity`,
  `TestFragmentsApplyInOrder`, `TestSQLConstructs`, `TestDatabaseState`,
  `TestSQLiteMigrationsGoDownThroughTheBaseline` green. Shared test database recreated
  (`make db-down && make db-up`), since open migration 002 changed. Full unit suite green on both
  backends (one PostgreSQL run hit `TestConcurrentPortWritersReserveOneAddress`; it passed 3/3 alone and
  in two further full runs: a parallel-package flake). `make lint` 0 issues. On scratch databases, both
  backends:
  - up leaves 2 foreign keys to `projects`;
  - a deleted project's instance survives;
  - down is refused, naming the reference, and the database is left dirty at version 1 with nothing
    changed;
  - `lightstack-migrate force 2`, removing the leftover, then down and up: 18 foreign keys, then 2 again.
- **T058 (2026-12-08)**: against a binary built with US7, every contract package is green (namespace);
  the CLI compute suite gives 63 passed, 0 failed, 1 known failure; `horizon_compat_test.sh` gives
  25/25; quickstart §3 is as specified. `HOST_TESTING.md` gained step 2.9 (US7) and was run end to end
  on this host, every step as expected; 2.8's Expect now allows `a`/`c` in either order (id order).
  Teardown leaves nothing.
- **T059**: the ticket checklist already carries US7 (updated when the scope changed); the follow-up
  ticket draft is deleted, now part of this feature.
- **HOST_TESTING.md coverage pass (2026-12-08)**: the "Validates" table now claims only what the steps
  prove (FR-008 moved to "not host-tested", with the unit test that covers it). Added:
  - in 2.3, a member's refused every-project report (FR-021);
  - in 2.9, the role assignment and credential removed, a network, another project's port on it and a
    volume kept (FR-025–FR-028);
  - a new 2.10, the rollback refused while a deleted project's resources exist, then `force 2`,
    cleanup, down (18 foreign keys) and up (2) (FR-029).

  "Not host-tested" names a unit test for each requirement left out. Run end to end on this host:
  every step as expected. 2.10's first draft used `podman exec -i`, which swallowed the rest of the
  pasted block; `-i` was dropped and `</dev/null` added.
- **Host test by the user, 2026-12-08** (`HOST_TESTING.md`, podman, stub mode): §0–§3 pass. Both
  Overviews answered `200` with 2 usage requests each and none after; Horizon's and the API's
  vCPU-hours agreed to the hundredth. The run found an ordering fault in the runbook: the deletion of
  `b` ran before the below-2.40, `detailed` and Horizon steps, and the 60 s retention swept `b`'s
  record before they ran (they answered 12 vCPU-hours, not 18; the behaviour was right). The deletion
  now runs as 2.7, right before the sweep in 2.8. The browser note lists `a`, `b`, `c` and `e`, and the
  runbook prefers `podman` over the `docker` wrapper.
- **Phase 11 gates (2026-12-08)**: `gofmt`, `go vet`, `make lint` clean; unit suite on PostgreSQL and
  SQLite, 21 packages each; all six contract packages in the namespace; CLI suites compute (63, 1 known),
  volume (2 volume-transfer failures), network (`network.router.removeport`) and keystone (19 failures,
  OSC unable to parse Lightstack's `404`) — each failure identical on the base `b776fa8`, so none comes
  from this branch. `HOST_TESTING.md` end to end on podman: every step as expected, 2.4/2.5 at 18 and 3
  in the new order, 2.9's deleted project's token `401` and its own report `["doomed"]`, 2.10's three
  deletes through the APIs `204` and the rollback then clean.


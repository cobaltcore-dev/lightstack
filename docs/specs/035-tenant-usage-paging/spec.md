# Feature Specification: Usage Reports — Paging and Upstream Parity

**Feature Branch**: `bugfix/667`
**Created**: 2026-12-08
**Status**: Draft
**Input**: GitHub issue cobaltcore-dev/cloud-storage#667 — "[BUG] - lightstack - Nova -
os-simple-tenant-usage ignores marker and limit, so Horizon's Overview pages forever once a project has
an instance", body and its one comment; scope widened in clarification (2026-12-08) to every
difference from upstream on the same endpoint.

## Background

The compute usage reports — one project's (show) and every project's (index) — list each instance a
project ran during a reporting window with its flavor and hours, plus the project's totals. From
compute microversion 2.40 the upstream reports are paged: `limit` caps the instances in one answer
and `marker`, an instance id, starts the answer after that instance. Lightstack advertises up to 2.90
and reads neither parameter. Every request returns every instance.

Horizon reads the reports in a loop: it asks for the page after the last instance it received and
stops only when a page comes back without instances. Lightstack answers that request with the same
instances again. The marker never advances and the loop never ends.

Consequences, measured on a single-node real-mode deployment with the Horizon chart:

- Project → Overview, the page after sign-in, and Admin → Overview never finish loading once one
  instance exists. A project without instances is unaffected: its first page is already empty.
- One stuck page view sends 400–800 requests per second to Lightstack. Horizon sets no request
  timeout, so the loop outlives the browser tab until Horizon restarts.
- Horizon appends every repeated page to its result, so its memory grows for as long as it loops.

The endpoint has behaved like this since it was added. Nothing regressed; it was never right.

Reading upstream for the paging contract turned up eight more differences on the same endpoint, none
of them a recorded divergence:

1. An empty report of one project answers zero-filled fields; upstream answers `{}`.
2. The vCPU, memory and disk totals are plain sums; upstream weights each instance by its hours, and
   Horizon labels them vCPU-, memory- and disk-hours — so Horizon shows wrong figures today.
3. An instance's `flavor` is an object; upstream gives the flavor's name.
4. Hours and `started_at` count from creation; upstream counts from launch, and leaves out instances
   that never launched.
5. The reporting window (`start`, `end`) is ignored, and deleted instances are never reported;
   upstream reports exactly the instances active in the window, deleted ones included.
6. The every-project report always lists instances; upstream lists them only when `detailed=1`.
7. Unknown query parameters are tolerated at every version; upstream refuses them from 2.75.
8. An instance's `state` is the upper-case server status; upstream gives the lower-case VM state, and
   `terminated` for a deleted instance.

This feature fixes all of them (clarification, 2026-12-08).

## Clarifications

### Session 2026-12-08

- Q: How is a marker that names a deleted instance handled? → A: Resolved from the retained instance
  action records (they outlive the instance, keep its project, and are kept for the action-retention
  period); paging continues after its position. Only a marker found among neither live instances nor
  action records is refused with `400`. (Superseded by the deleted-instance answer below.)
- Q: Where is a marker looked up — the report's scope or every project (upstream)? → A: Every
  project, as upstream. A marker naming another project's instance is accepted and the page starts
  after its position in the project-then-id order; only a marker naming no instance anywhere is
  refused with `400`.
- Q: Where does the Horizon pass (now FR-024) run? → A: The stub-mode compose Horizon stack
  (`deployments/docker-compose-horizon.yml`, PostgreSQL) with at least one instance; SQLite is covered
  by the tests on both backends.
- Q: Do the report's seven pre-existing differences from upstream (research.md R9, D1–D7) stay out of
  scope? → A: No — this feature fixes all seven on this endpoint: the empty page's `{}`, hour-weighted
  totals, the flavor's name, the launch time, the reporting window with deleted instances in it, the
  `detailed` flag, and refusing unknown query parameters from 2.75.
- Q: How are deleted instances kept for the report? → A: A new table of deleted instances, written in
  the deleting transaction: id, project, name, flavor name and figures, launch time, termination
  time. The report covers live instances plus these records; `instances` itself stays hard-deleted.
- Q: How long are deleted-instance records kept? → A: As long as the action records:
  `nova.instance_action_retention` (90 days by default) after termination, removed by the same
  periodic sweep.
- Q: With the deleted-instance table, where is a deleted instance's marker looked up? → A: Live
  instances, then the deleted-instance table — the set the report pages over. The action-record
  fallback (first answer above) is dropped; a marker for an instance deleted before this change ships
  is refused with `400`.
- Q: Is `server_usages[].state` (upper-case server status today, lower-case VM state upstream) brought
  to upstream too? → A: Yes: upstream's VM state, mapped from the server status by the reverse of
  upstream's state map, and `terminated` for a deleted instance.
- Q: Do deleted-instance records keep a foreign key to their project? → A: No. They outlive their
  project until the retention sweep removes them, and the every-project report keeps showing that
  usage, as upstream (which never learns of a project's deletion).
- Q: Is the project-deletion bypass (a project's deletion cascades its servers, networks and volumes
  away without any service's delete) fixed in this feature, and how? → A: Yes, by matching upstream:
  deleting a project removes the project and what Keystone owns of it, and every service's resources
  survive it (user decision, 2026-12-08).
- Q: Which foreign keys to `projects` go? → A: Every one on a service-owned table — `instances`,
  `server_groups`, `networks`, `subnets`, `ports`, `routers`, `floating_ips`, `port_forwardings`,
  `security_groups`, `subnet_pools`, `address_scopes`, `volumes`, `snapshots`, `volume_groups`,
  `images` (whose `SET NULL` would erase the owner) — and the one on `quotas`. `role_assignments` and
  `credentials` keep their cascade: Keystone deletes those with the project.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - The Overview loads (Priority: P1)

A project member signs in to Horizon. The Project Overview opens with the project's usage, whether
the project runs no instances, one, or many. An administrator opens Admin → Overview and sees every
project's usage. Each page view costs Lightstack a small, fixed number of usage requests, and nothing
keeps calling after the page has rendered.

**Why this priority**: Overview is the first page after sign-in. Today a fresh login on any project
with an instance lands on a page that never loads, and keeps Lightstack busy indefinitely.

**Independent Test**: With one or more instances in a project, sign in to Horizon, open Project →
Overview and Admin → Overview, and count the usage requests in Lightstack's request log: the pages
render and the count stops.

**Acceptance Scenarios**:

1. **Given** a project with one instance, **When** a member opens Project → Overview, **Then** the
   page renders with that instance's usage and Lightstack logs a finite number of usage requests for
   the view (two: the page and the empty page after it).
2. **Given** several projects with instances, **When** an administrator opens Admin → Overview,
   **Then** the page renders with every project's usage and the request count is finite.
3. **Given** a project without instances, **When** a member opens Project → Overview, **Then** the
   page renders with no usage.

---

### User Story 2 - A client pages through the usage report (Priority: P1)

A client — Horizon, the OpenStack CLI, a script — that negotiates microversion 2.40 or later asks for
a usage report and receives at most `limit` instances, ordered by project and then instance id. The
answer names the next page when there may be one. Asking with a marker returns the instances after
it. Adding up the pages gives the same instances and the same totals as one unpaged report.

**Why this priority**: This is the contract the loop in Story 1 relies on, and any other client
written against upstream relies on it too. Story 1 cannot hold without it.

**Independent Test**: Create N instances in a project, request the project's report with `limit=1`
and follow each next page until an empty one: exactly N+1 requests, each instance once, and the sum
of the page totals equals the unpaged totals. Repeat for the every-project report.

**Acceptance Scenarios**:

1. **Given** a project with N instances, **When** a client requests the report with `limit=1` and
   follows each page's marker, **Then** it receives N pages of one instance each, every instance
   exactly once in project-then-id order, then one page without instances: N+1 requests in all.
2. **Given** the same pages, **When** their totals are added up, **Then** hours, vCPU, memory and
   disk totals equal those of a single request without `limit`.
3. **Given** a page that holds the effective limit of instances, **When** it is returned, **Then** it
   carries a `next` link to the request's own address, with its other query parameters kept and
   `marker` set to the page's last instance id. **Given** a page with fewer, **Then** it carries no
   link.
4. **Given** a marker naming the last instance, **When** the report is requested, **Then** it holds
   no instances.
5. **Given** an every-project report whose page boundary falls inside one project's instances,
   **When** both pages are read, **Then** that project appears on both, each entry totalling only the
   instances on its own page.
6. **Given** no `limit`, **When** the report is requested, **Then** a page holds at most 1000
   instances; **given** `limit=5000`, **then** at most 1000 as well, without an error.
7. **Given** a page whose last instance is deleted before the next request, **When** the client
   requests the next page with that marker, **Then** the page continues after the deleted instance.

---

### User Story 3 - The figures mean what upstream says they mean (Priority: P1)

An administrator or a project member reads a usage report for a window — this month, last week — and
gets the instances that ran during that window, deleted ones included, each with its flavor's name,
its launch and termination times, its VM state, and its hours within the window. The project's totals
are hours and resource-hours: vCPU-hours, memory-MB-hours, disk-GB-hours. Horizon's Usage Summary and
its per-instance table show the same numbers they would against upstream.

**Why this priority**: A usage report exists to say how much was used. Today's totals are counts, not
hours; the window is ignored; and deleted instances — the ones a bill most often disputes — are
missing. Horizon shows the wrong figures under the right labels.

**Independent Test**: Launch two instances of a known flavor at known times, delete one at a known
time, and request a report for a window that cuts both: each instance's hours, the totals and the
deleted instance's `terminated` entry match hand-computed values.

**Acceptance Scenarios**:

1. **Given** an instance of 2 vCPUs, 1024 MB and 10 GB launched 3 hours before the window's end and
   still running, **When** the report covers the last 5 hours, **Then** its hours are 3 and the
   project's totals are 3 hours, 6 vCPU-hours, 3072 MB-hours and 30 GB-hours.
2. **Given** an instance launched before the window's start, **When** the report is requested,
   **Then** its hours count from the window's start, not from its launch.
3. **Given** an instance deleted inside the window, **When** the report is requested, **Then** it is
   listed with `state` `terminated`, `ended_at` its termination time and hours up to that time.
4. **Given** an instance that ended before the window starts, or launched after it ends, or never
   launched, **When** the report is requested, **Then** it is not listed.
5. **Given** any listed instance, **Then** `flavor` is its flavor's name, `started_at` its launch
   time, and `state` its lower-case VM state (`active`, `stopped`, `building`, `error`, …).
6. **Given** a project with no instance in the window, **When** its report is requested, **Then** the
   answer is `{"tenant_usage": {}}`.

---

### User Story 4 - Requests are checked as upstream checks them (Priority: P2)

A client that sends a bad marker, a `limit` that is not a non-negative integer, a window that does not
parse or ends before it starts, or — from 2.75 — a parameter the report does not know, receives `400`
with upstream's message instead of a report.

**Why this priority**: A silently ignored marker is what started the loop. Refusing what cannot be
honoured keeps a client from mistaking a different question's answer for its own.

**Independent Test**: Request a report with a random UUID as marker, with `limit=-1`, with
`limit=abc`, with `start=yesterday`, with `start` after `end`, and with `foo=1` at 2.75; each answers
`400`. Repeat the last at 2.74: it succeeds.

**Acceptance Scenarios**:

1. **Given** a marker that names no instance in any project, live or deleted, **When** the report is
   requested at 2.40 or later, **Then** Lightstack answers `400` with
   `Marker <marker> could not be found.`
2. **Given** `limit=-1` or a non-integer `limit`, **When** the report is requested at 2.40 or later,
   **Then** Lightstack answers `400`.
3. **Given** a `start` or `end` in none of upstream's three formats, **When** the report is
   requested, **Then** Lightstack answers `400` with
   `Invalid datetime string: Datetime is in invalid format`.
4. **Given** `start` not before `end`, **When** the report is requested, **Then** Lightstack answers
   `400` with `Invalid start time. The start time cannot occur after the end time.`
5. **Given** a query parameter outside the report's set, **When** the report is requested at 2.75 or
   later, **Then** Lightstack answers `400` naming it; below 2.75 it is ignored.

---

### User Story 5 - The every-project report lists instances only on request (Priority: P3)

An administrator who asks for the every-project report without `detailed=1` gets each project's totals
without its instance list; with `detailed=1`, the instance lists too. One project's report always
lists its instances.

**Why this priority**: Horizon and the CLI always ask with `detailed=1`, so nothing visible breaks
today; the undetailed form only matters to scripts written against upstream.

**Independent Test**: Request the every-project report with and without `detailed=1` and compare the
presence of `server_usages`.

**Acceptance Scenarios**:

1. **Given** no `detailed` or any value but `1`, **When** the every-project report is requested,
   **Then** no entry carries `server_usages`; totals are unchanged.
2. **Given** `detailed=1`, **Then** every entry carries `server_usages`.
3. **Given** a full page without `detailed`, **Then** its next link still names the page's last
   instance.

---

### User Story 6 - Older clients keep the unpaged report (Priority: P3)

A client that negotiates a microversion below 2.40 receives the report without paging: `limit` and
`marker` are ignored and no link is added. The report holds at most 1000 instances. The window, the
figures and the checks of Stories 3–5 apply at every version.

**Why this priority**: Older clients never page, so nothing loops for them. The cap only bounds the
answer as upstream does.

**Independent Test**: With microversion 2.39, request a report with `limit=1` and a marker: every
instance in the window up to 1000 comes back, without a link.

**Acceptance Scenarios**:

1. **Given** microversion 2.39 and a project with three instances, **When** the report is requested
   with `limit=1` and a marker, **Then** all three instances are returned and no link is present.
2. **Given** microversion 2.39 and more than 1000 instances, **When** the report is requested,
   **Then** the first 1000 in project-then-id order are returned.

---

### User Story 7 - Deleting a project leaves its resources, as upstream (Priority: P2)

An administrator deletes a project in Horizon (Identity → Projects) or with `openstack project
delete`. The project and its role assignments and credentials go. Its servers, networks, ports,
routers, floating IPs, security groups, volumes, snapshots, images and quotas stay, still carrying the
project's id: an administrator still lists them and deletes them through the services' own delete,
which tears down what they run and records what they used. Other projects keep their ports and
floating IPs on networks the deleted project owned.

**Why this priority**: Today the database's cascade removes every record of a deleted project's
resources while, in real mode, its guests keep running with nothing left that knows them; their usage
vanishes from the reports this feature makes correct; and other projects lose their ports on a shared
network the project owned. Upstream deletes the project only.

**Independent Test**: Give a project a server, a network with a port, a volume and a private image;
let another project attach a port to that network; delete the project through the Identity API. Every
resource is still there, listed for an administrator; deleting the server then writes its usage record.

**Acceptance Scenarios**:

1. **Given** a project with a server, a network, a subnet, a port, a router, a floating IP, a
   security group, a volume, a snapshot and a private image, **When** the project is deleted, **Then**
   every one of them still exists with the project's id, and its role assignments and credentials do
   not.
2. **Given** that deleted project's server, **When** an administrator deletes it through the compute
   API, **Then** the deletion succeeds, writes the deleted-instance record and removes its ports.
3. **Given** a network owned by a project and a port of another project on it, **When** the owning
   project is deleted, **Then** the other project's port and its floating IP remain.
4. **Given** a deleted project with a running server, **When** an administrator reads the
   every-project usage report, **Then** that server's usage is in it.

---

### Edge Cases

- **No microversion header**: Lightstack treats it as its current version, as on every other compute
  endpoint (constitution register entry 2), so paging applies and, from 2.75, unknown parameters are
  refused.
- **No `start` and no `end`**: Both default to the time of the request, as upstream; the window is
  empty in length and reports the instances running at that moment with no hours. Horizon and the CLI
  always send both.
- **`end` in the future**: The window stops at the time of the request, as upstream; the reported
  `stop` says so.
- **Marker naming an instance deleted since the previous page**: Its deleted-instance record names its
  project, so the page continues after its position, as upstream's does. A marker for an instance
  deleted longer ago than the retention period, or before this feature shipped, names nothing and is
  refused with `400`.
- **Marker naming another project's instance**: Accepted, as upstream. The page starts after that
  instance's position in the project-then-id order, so one project's report holds the requested
  project's instances from its first one if the marker's project sorts before it, and none if it sorts
  after. The report reveals nothing about the foreign instance beyond the fact that its id exists.
- **Marker naming an instance outside the window**: Accepted; the marker is a position, not a member
  of the page, as upstream.
- **`limit=0`**: Accepted, as upstream accepts it; the page holds no instances and carries no link.
- **Instance created or deleted between pages**: Paging is by position after the marker in a stable
  order, so an instance created behind the marker is not seen, one created ahead of it is, and no
  instance is returned twice. An instance deleted between pages keeps its position.
- **Instance without a flavor**: Listed with `flavor` `""` and no resource figures; its hours count,
  its resource-hours do not.
- **Server statuses that upstream derives from a task** (`REBOOT`, `HARD_REBOOT`, `REBUILD`,
  `MIGRATING`, …): their VM state is `active`, as upstream's state map has it.
- **A project deleted after its instances were deleted**: Its deleted-instance records stay; both
  reports keep showing that usage until the retention sweep removes them. An administrator's report
  of one project takes the id as given, as upstream's: an id that never named a project answers `{}`.
- **A deleted project's resources are named by id**: an administrator shows, updates and deletes them
  as any project's, and deletes its compute quotas through `DELETE /os-quota-sets/{id}`. Naming the
  deleted project by name, or creating a resource for it, answers as for any unknown project, as it
  does today.
- **A token scoped to a project that is deleted or disabled** stops validating (`401`), as upstream
  Keystone's: otherwise it could create resources in a project that no longer exists.
- **The default security group of a deleted project** stays, as upstream's does.
- **Every-project report when no project has instances in the window**: `{"tenant_usages": []}`, no
  link.
- **OSC's `usage list` sends `detailed=True`** (openstacksdk 10.4): not `1`, so no instance list,
  and OSC's `Servers` column stays empty — as against Flamingo Nova, which reads `detailed` the same
  way (decided 2026-12-08: match upstream, no lenient reading).
- **A page holding exactly the remaining instances**: It is full, so it carries a link; the next page
  is empty. This costs a client one extra request and is upstream's behaviour.

## Requirements *(mandatory)*

### Functional Requirements

**Paging at 2.40 and later**

- **FR-001**: Both usage reports (one project's and every project's) MUST order instances by project
  id and then instance id, both ascending, at every microversion.
- **FR-002**: At 2.40 or later, both reports MUST return at most `limit` instances. Without `limit`
  the limit MUST be 1000; a `limit` above 1000 MUST be lowered to 1000 without an error; `limit=0`
  MUST return no instances.
- **FR-003**: At 2.40 or later, `limit` that is negative or not an integer MUST be refused with
  `400`.
- **FR-004**: At 2.40 or later, a `marker` MUST start the page with the first instance after the
  marker's instance in the FR-001 order.
- **FR-005**: At 2.40 or later, a `marker` MUST be resolved among the live instances of every project
  and, failing that, among the deleted-instance records (FR-017) of every project, as upstream's
  elevated lookup does. The page MUST start after the marker's position in the FR-001 order, whether
  the marker is live or deleted, inside or outside the window, and whichever project it belongs to. A
  marker found in neither MUST be refused with `400` and the message
  `Marker <marker> could not be found.`
- **FR-006**: The totals of a page MUST cover only the instances on that page, so that the sum over
  all pages equals the totals of an unpaged report.
- **FR-007**: A page holding exactly the effective limit of instances — `limit` after the FR-002 cap,
  1000 when absent, and above zero — MUST carry a links list with one `next` entry, under
  `tenant_usage_links` for one project's report and `tenant_usages_links` for every project's. Its
  address MUST be the request's own, with every other query parameter kept and `marker` set to the
  page's last instance id. A page holding fewer MUST carry no links list.
- **FR-008**: In the every-project report, a project whose instances span pages MUST appear on each
  of those pages with an entry covering only that page's instances.

**Below 2.40**

- **FR-009**: Below 2.40, both reports MUST ignore `limit` and `marker`, carry no links list, and
  return at most the first 1000 instances in the FR-001 order. Every other requirement applies.

**The reporting window**

- **FR-010**: `start` and `end` MUST be accepted in upstream's three formats —
  `YYYY-MM-DDTHH:MM:SS`, `YYYY-MM-DDTHH:MM:SS.ffffff` and `YYYY-MM-DD HH:MM:SS.ffffff` — and read as
  UTC. An absent value MUST default to the time of the request. `end` later than the time of the
  request MUST be lowered to it. A value in none of the formats MUST be refused with `400`
  `Invalid datetime string: Datetime is in invalid format`; `start` not before `end` MUST be refused
  with `400` `Invalid start time. The start time cannot occur after the end time.` When both are
  absent, the request MUST NOT be refused.
- **FR-011**: A report MUST list exactly the instances, live or deleted, that launched before `end`
  and had not terminated by `start`. An instance that never launched MUST NOT be listed.
- **FR-012**: An instance's `hours` MUST be the time, in hours, between the later of its launch and
  `start` and the earlier of its termination and `end`. Each project entry's `start` and `stop` MUST
  be the window after FR-010's lowering.

**Figures and fields**

- **FR-013**: Each project entry's `total_hours` MUST be the sum of its instances' `hours`;
  `total_vcpus_usage`, `total_memory_mb_usage` and `total_local_gb_usage` MUST be the sums of each
  instance's `vcpus`, `memory_mb` and `local_gb` multiplied by its `hours`.
- **FR-014**: Each instance's `flavor` MUST be its flavor's name, `""` without one; `vcpus`,
  `memory_mb` and `local_gb` MUST be the flavor's figures, `local_gb` being its root plus ephemeral
  disk, and 0 without a flavor.
- **FR-015**: Each instance's `started_at` MUST be its launch time; `ended_at` its termination time or
  `null`; `uptime` the whole seconds from launch to termination, or to the time of the request while
  it runs.
- **FR-016**: Each instance's `state` MUST be `terminated` once it has terminated, and otherwise its
  upstream VM state in lower case, derived from the server status by the reverse of upstream's state
  map (`ACTIVE` → `active`, `SHUTOFF` → `stopped`, `BUILD` → `building`, `ERROR` → `error`, `PAUSED`
  → `paused`, `SUSPENDED` → `suspended`, `RESCUE` → `rescued`, `VERIFY_RESIZE` → `resized`,
  `SHELVED` → `shelved`, `SHELVED_OFFLOADED` → `shelved_offloaded`; a status upstream derives from a
  task, such as `REBOOT`, `HARD_REBOOT`, `REBUILD` or `MIGRATING`, → `active`). A status outside
  the map MUST be reported in lower case, never as `active`.
- **FR-017**: Deleting an instance MUST record, in the same transaction that removes it, its id,
  project, name, flavor name and figures, launch time and termination time. The record MUST NOT depend on its project
  still
  existing. Records MUST be removed by the periodic sweep that removes action records, once their
  termination is older than `nova.instance_action_retention`; a retention of 0 or less keeps them, as
  it keeps action records.
- **FR-018**: One project's report with no instance on the page MUST answer `{"tenant_usage": {}}`,
  at every microversion.
- **FR-019**: The every-project report MUST include each entry's `server_usages` only when `detailed`
  is `1`; one project's report MUST always include it. Paging and links MUST NOT depend on `detailed`.

**Query parameters**

- **FR-020**: From 2.75, a query parameter outside the report's set — `start`, `end`, `limit`,
  `marker`, and `detailed` on the every-project report — MUST be refused with `400`
  `Additional properties are not allowed ('<name>' was unexpected)`. Below 2.75, unknown parameters
  MUST be ignored.

**Deleting a project (User Story 7)**

- **FR-025**: Deleting a project MUST delete the project, its role assignments and its credentials,
  and nothing else.
- **FR-026**: Servers, server groups, networks, subnets, ports, routers, floating IPs, port
  forwardings, security groups, subnet pools, address scopes, volumes, snapshots, volume groups,
  images and quotas MUST NOT depend on their project existing: a project's deletion leaves them, their
  project id unchanged, an image's owner included.
- **FR-027**: A deleted project's resources MUST stay listable by an administrator and deletable by
  an administrator by id through each service's own delete (upstream's `admin_or_owner`), with that
  delete's teardown and records; its compute quotas through `DELETE /os-quota-sets/{id}`; and one
  project's usage report MUST answer an administrator for its id.
- **FR-028**: A project's deletion MUST NOT remove another project's resources, including its ports
  and floating IPs on a network the deleted project owned.
- **FR-029**: The schema change MUST apply and roll back on both backends. On SQLite it rebuilds tables
  other tables reference, so it MUST run with foreign keys off, as SQLite's table-rebuild procedure
  requires, and MUST refuse to commit a dangling reference.
- **FR-030**: A migration fragment MUST be able to ask for foreign keys off on SQLite, and the open
  release migration and the frozen release migration assembled from it MUST then run that way.
- **FR-031**: A token scoped to a project MUST stop validating once the project is deleted or
  disabled (`401`), in Keystone's token validation and in every service's authentication, as upstream
  Keystone's tokens do.

**Unchanged**

- **FR-021**: Who may read which report MUST NOT change: the every-project report stays
  administrator-only, and one project's report resolves its target project as it does today.
- **FR-022**: Both reports MUST behave the same on PostgreSQL and on SQLite.

**Verification**

- **FR-023**: Tests for FR-001–FR-020 MUST be written first and seen failing, and MUST run on both
  database backends. They MUST cover at least: N instances paged with `limit=1` taking N+1 requests;
  the sum of page totals against the unpaged totals; the marker on the last instance; the marker of an
  instance deleted after the previous page; the unknown marker; another project's marker on one
  project's report (sorting before and after the requested project); the `limit` bounds (absent, `0`,
  `-1`, non-integer, above 1000); the link on a full page and its absence on a short one; the unpaged
  behaviour below 2.40; hand-computed hours and resource-hours for instances that start before, end
  inside and run past the window; a deleted instance in and out of the window; an unlaunched instance;
  the three window formats and both window refusals; the state map; the empty `{}`; `detailed`; an
  unknown parameter at 2.74 and 2.75; the deleted-instance record written on delete, surviving its
  project, and swept after the retention period; a project's deletion leaving each resource of
  FR-026 and removing its role assignments and credentials; a deleted project's server deleted by an
  administrator with its record written; another project's port on a deleted project's network
  surviving; a foreign-keys-off fragment applied, rolled back and frozen on SQLite.
- **FR-024**: A Horizon pass on the stub-mode compose Horizon stack, with at least one instance, MUST
  show Project → Overview and Admin → Overview rendering, with a finite number of usage requests in
  Lightstack's request log, and the Usage Summary's vCPU-hours matching the report.

### Key Entities

- **Usage report**: per project, the instances active in the window on the page, each with its
  flavor's name and figures, launch and termination times, VM state, hours and uptime, and the
  project's totals over those instances in hours and resource-hours.
- **Reporting window**: `start` to `end`, defaulting to the time of the request, `end` lowered to it.
- **Page**: an ordered slice of instances, bounded by `limit`, started after `marker`, optionally
  followed by a `next` link.
- **Marker**: the id of the last instance a client received; it names a position, not a project. Its
  position comes from the live instance or, once deleted, from its deleted-instance record.
- **Project's resources**: the servers, networks, ports, routers, floating IPs, security groups,
  volumes, snapshots, images and quotas that carry a project's id; they belong to their service, not
  to the project's record, and outlive it.
- **Deleted-instance record**: what a deleted instance leaves for the report — id, project, name,
  flavor name and figures, launch and termination times. Written when the instance is
  deleted, independent of its project, removed with the action records after the retention period.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: Project → Overview and Admin → Overview render for a project with at least one
  instance, in a Horizon pass on the stub-mode compose Horizon stack.
- **SC-002**: One Overview view of a project with up to 1000 instances causes exactly two usage
  requests (the page and the empty page after it), down from an unbounded stream of 400–800 per
  second.
- **SC-003**: For N instances, paging with a limit of one takes exactly N+1 requests and returns each
  instance exactly once.
- **SC-004**: Summing the totals of all pages matches the totals of the unpaged report within
  rounding, on both database backends.
- **SC-005**: For a fixture of instances with known flavors, launch and termination times, every
  reported `hours` and every total matches the hand-computed value within one second's worth of hours.
- **SC-006**: An instance deleted during a window appears in that window's report, with `terminated`
  and its termination time, for the whole retention period after its deletion.
- **SC-007**: Every malformed or unresolvable parameter in FR-003, FR-005, FR-010 and FR-020 is
  answered with `400`; none returns a report.
- **SC-008**: A client negotiating below 2.40 receives every instance in its window, up to 1000,
  without paging.
- **SC-009**: After a project with one resource of each kind in FR-026 is deleted, every one of them is
  still there, and an administrator deletes each through its service.

## Assumptions

- **The upstream contract is the reference.** Nova at `stable/2025.2` (the constitution's target):
  `simple_tenant_usage.py`, its query schemas and view, `common.py`'s paging helpers and
  `db/main/api.py`'s `instance_get_active_by_window_joined`; read for this spec (research.md).
- **The 1000 cap is fixed.** Lightstack has no configurable compute `max_limit`; 1000 is upstream's
  default and the default the server listing already uses.
- **Deleted instances are kept in a table of their own** (clarifications), not by keeping their
  `instances` rows: one delete path writes them, and no other query on `instances` changes.
- **Instances deleted before this feature ships** left nothing to report and cannot be recovered;
  their usage is absent from windows that include them, and their ids are unknown markers.
- **A project's deletion no longer removes its resources** (User Story 7): they stay until an
  administrator deletes them, as upstream. Lightstack keeps no list of "resources of deleted projects";
  an administrator finds them by listing every project's resources and comparing owners with the
  project list, as upstream.
- **The marker resolves in every project, as upstream (decided 2026-12-08).** Upstream's lookup is
  elevated, so it answers `200` for a real foreign instance id and `400` for an invented one: a caller
  can learn that an instance id exists somewhere, nothing more. Accepted for parity. It differs from
  Lightstack's server listing, which resolves its marker in the caller's scope; aligning the two is not
  part of this change.
- **Lightstack's flavors have no ephemeral disk**, so `local_gb` equals the flavor's disk.
- **The next link's address** is built the way Lightstack builds its other self links, so it names the
  address the client used.

## Out of Scope

- **Horizon's missing request timeout** in the Horizon chart, which turns any request that never ends
  into permanent load. Its own ticket.
- **`GET /v3/auth/catalog` answering `404`.** Horizon does not use it.
- **Resolving a deleted project by name**, reading its quotas, and creating a resource for it:
  unchanged, answered as for any unknown project (SPEC-023's choice).
- **Refusing unknown query parameters from 2.75 on other compute endpoints.** FR-020 covers this
  endpoint only.

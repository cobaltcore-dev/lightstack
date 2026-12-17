<!--
SYNC IMPACT REPORT — constitution amendment
===========================================
Version change: 2.0.0 → 2.1.0 (MINOR — Article I's necessity limit admits a security ground;
entries 6, 7 and 8 in the Known Divergences register; refined 2026-12-21: Article II's reservation
exception, limit 4, covers a live process's failed removal).

Modified principles:
  - I. OpenStack API Compatibility — the exception's first limit (Necessity) gains a third ground:
    matching upstream would leave open an attack that a rule of upstream's own exists to stop. The
    other three limits are unchanged.
  - II. Synchronous Operations — the reservation exception's fourth limit: the periodic pass also
    corrects a reservation a live process's request left when its removal failed, once no request of
    that process holds it; a held reservation is never touched (refined 2026-12-21).

Changed sections:
  - Known Divergences from Upstream: entry 6, a `web-download` image import answers `202` after the
    fetch (SPEC-038 FR-021); entry 7, image imports refuse unspecified addresses (SPEC-038 FR-022);
    entry 8, an image a stopped process left mid-write becomes `killed` (SPEC-038 FR-020).
  - Amendment Log: entry for v2.1.0.

Added sections: none.
Removed sections: none.

Template deferral check (templates are never edited — report only):
  - ✅ $HOME/.specify/templates/plan-template.md — Constitution Check still defers
    ("[Gates determined based on constitution file]", line 34).
  - ✅ $HOME/.specify/templates/spec-template.md, tasks-template.md — no register entry named.

Runtime guidance updated in the repo:
  - docs/specs/038-image-release-api/ — spec (FR-020, FR-021, FR-022), plan (Constitution Check),
    research (R9, R10, R12).
  - ✅ docs/UPGRADING.md — the synchronous `web-download` answer, the refused unspecified
    addresses and the `killed` correction.

Follow-up TODOs (carried from v2.0.0):
  - ⚠ CLAUDE.md "The Nine Articles (Constitution)" and .claude/memory/constitution.md (v1.0,
    "Library-First" …) still describe a different, generic document (flagged since v1.2.0; unchanged
    here — needs a decision).
  - ⚠ README.md:587 and docs/API_COVERAGE_REPORT.md:127 quote 35 MB as historical measurements; left
    as recorded (carried from v1.3.0).
  - ⚠ Dated reports (docs/compatibility/OPENSTACK_COMPATIBILITY_REPORT.md, docs/blueprint.md,
    ROADMAP.md, CHANGELOG.md) keep the release they were written against.
-->

# Lightstack Constitution

## Core Principles

### I. OpenStack API Compatibility (NON-NEGOTIABLE)
Lightstack MUST maintain 100% API compatibility with the two newest stable OpenStack releases, one
at a time, selected by `api_version`: `actual`, the newest, or `previous`, the one before it.
- All API endpoints must match the selected release's specifications exactly
- Horizon dashboard (the selected release's version) must work without modification
- OpenStack CLI tools must function identically to native OpenStack
- API responses must match expected JSON structure, fields, and data types
- Microversion support follows the selected release's microversion ranges

**Verification**: Every feature must pass contract tests using real OpenStack clients (Horizon, python-openstackclient, gophercloud).

**Permitted exception — recorded deliberate divergence** (added in v1.2.0). A divergence from
upstream behaviour does NOT violate this principle when it satisfies **all four** limits below.
Anything failing any one of them is a defect, not a divergence:

1. **Necessity.** Upstream's behaviour is either not implementable against Lightstack's data model, or
   matching it would break callers that work today, or matching it would leave open an attack that a
   rule of upstream's own exists to stop — a gap in upstream's implementation of that rule, not a
   rule Lightstack would prefer. Convenience, effort and taste are not grounds.
2. **Recorded as a requirement.** The divergence is stated as a functional requirement in the
   feature's spec — not as a code comment, not as a row in a plan's tradeoff table, and not as a
   commit message. A reader of the spec must be able to find it without reading the code.
3. **Narrow and enumerated.** The divergence names exactly the surface it applies to. "This endpoint
   behaves differently" is not enumerable; "these five query parameters are refused" is.
4. **Never silent.** A client MUST be able to detect the divergence from the response it receives.
   A divergence a client cannot see is indistinguishable from a bug, and every defect this project
   has spent a feature repairing had that shape: a success status over a discarded intent.

Every divergence meeting these limits MUST also appear in the register below. The register exists
because the third entry in it survived undocumented across releases and was found only by reading
upstream's own guide during a later feature's research — nobody had known to look.

**Rationale**: this principle as originally written was contradicted by code already merged to
`main` in three places. Leaving it that way meant each new feature re-justifying the same departure
in its own plan, which an analysis pass correctly rated a critical conflict: a justification in a
plan is not an amendment. The exception is therefore stated once, with its limits, exactly as the
Article II exception was in v1.1.0.

### II. Synchronous Operations
All API operations complete before returning - no message queues, no async state machines.
- VM creation: libvirt calls complete within API request
- Network operations: namespace/bridge creation happens immediately
- Volume operations: storage backend operations complete synchronously
- Database updates happen within the same transaction as the operation

**Rationale**: Simplicity over scalability. Trade throughput for debuggability and operational simplicity.

**Permitted exception — stateless reconciliation loops** (added in v1.1.0; scope stated in v1.6.0). A
periodic loop that compares recorded state against observed reality and corrects one from the other is
NOT an async worker and does not violate this principle. It corrects the record where reality is
authoritative — a guest that crashed — and makes reality match the record where the record is — a
node's firewall, NAT, bridges and DHCP, rebuilt from the database where a record holds them and
removed where none does any more. It removes only state of its own making, recognisable as such, and
removes nothing on a read of the records it knows to be incomplete. Either way:

- It carries no queue, no job records, no retries and no per-request state.
- It never defers work an API request should have done — every API operation still completes before
  returning, and persists its own result. A request that changes node-local state applies it on the
  node that holds that state before answering — itself, or another node it asks through a
  synchronous, bounded call — or fails and undoes it ("a change undone when its external work fails",
  below); a deletion removes that state before its record ("a removal applied before its record
  goes", below).
- It exists only to correct drift: a guest that crashed, a resource removed out of band, a record that
  has aged past its retention, or node-local state lost to a restart or edited by hand. For node-local
  state it also covers three cases no request can reach without a queue: state on the nodes other than
  the one a change applies on, a request whose process stopped after storing its change, and a node
  whose own undo could not restore its state after the request had already answered with an error.

A loop that accepts work from a request, or that an API response waits on, remains forbidden.

**Permitted exception — reservation around external work** (added in v1.3.0; fourth limit amended in
v1.4.0). An operation whose
external work — a storage, libvirt, network or HTTP call — cannot run inside a database transaction
MAY record its result in two short transactions around that work instead of one. It does not violate
this principle when all of the following hold:

- The first transaction makes the operation's checks (quota, locks) and records a reservation: a row
  in a transitional state such as `creating`, which counts against every limit the finished row
  would count against.
- The external work runs after that transaction commits and before the next one begins. No
  transaction is open across it.
- The request finalises the row, or removes it together with any partial external result, before it
  returns. The client receives the response the single-transaction form would have given.
- A reservation left by a process that stopped mid-request is corrected by the node that made it:
  the row is set to `error` — at startup, or by a periodic pass once its owner has stopped — and its
  partial result is reclaimed when the resource is deleted, as upstream. The correction is a
  stateless pass that accepts no work. The same pass corrects a reservation a live process's request
  left because the removal itself failed — a database outage, a lock held past its bounded wait — once
  no request of that process holds it any more: it completes that removal, compare-and-set, and never
  touches a reservation a request still holds.

**Rationale**: a transaction held across external work holds its locks for the length of that work —
on SQLite, the whole database's write lock for as long as an image copy takes. The work itself can
never be inside the transaction, so "the same transaction as the operation" was never achievable for
these operations. What the principle protects still holds: the request completes before it answers.
The correction leaves the partial result to the resource's delete because it cannot prove the owner
stopped: a process whose liveness signal lapsed — a database outage, a paused process — may still
be writing that result, and removing it from under a live operation is worse than leaving it to the
delete that cleans up the `error` resource anyway.

**Permitted exception — a change undone when its external work fails** (added in v1.6.0). An
operation whose external work only applies node-local state derived from database records — a
floating IP's NAT and filter, a firewall rebuilt from security-group membership and rules — MAY
store its change to those records in one short transaction, do the external work, and undo the change
in a second transaction if the work fails. It does not violate this principle when all of the
following hold:

- Every record the operation stores, changes or removes is a complete final state without the
  external work: the node-local state is derived from the records alone, and the reconciliation loop
  re-asserts or removes it on every node. A resource whose external work produces what its record
  cannot derive again — a volume's backing storage, a guest's disk — keeps the reservation exception
  above. A stored record counts against its limits from the first transaction on, as a reservation
  would, and an undo that removes it releases them.
- The first transaction makes the operation's checks, takes its locks and stores the change. The
  external work runs after it commits and before any second transaction begins. No transaction is
  open across it.
- If the external work fails, the second transaction undoes exactly this request's change — a
  record it created is removed, one it removed is restored, one it changed is put back — on each
  record only if it still holds what this request left, so a later change by another request
  stays. The node-local state is then re-applied from the restored records, and the request answers
  as one transaction would have: an error, nothing changed.
- Every external step on the request path, and every wait for other work on the same node-local
  state, is bounded at one second (Article III). A step or wait that exceeds it is a failed external
  step.
- A change whose process stopped mid-request stays stored, as a committed single-transaction change
  would. It is a valid final state, not a reservation, and the node's reconciliation loop applies it
  within one interval — adding what the records hold and removing what they no longer hold.

**Rationale**: a record whose node-local state is derived from it is complete the moment it commits.
The loop builds that state from it on every node, the serving node included after a restart, so a
transitional row would tell readers that something is unfinished when nothing is. What the
reservation's limits protect is kept: no transaction is held across external work, a limit counts the
row from the first transaction, and the answer is the one the single-transaction form would have
given. What they add for resources the loop cannot rebuild — a transitional state other requests
must respect, an `error` state for an interrupted one — has nothing to apply to. Network creation
already has this shape — the row first, then the bridge, and a bridge that cannot be created takes the
row back — and SPEC-033 makes its undo compare-and-set.

**Permitted exception — a removal applied before its record goes** (added in v1.6.0, refined
2026-11-20). An operation that deletes a record whose node-local state is derived from it alone MAY
remove that state first and delete the record after, outside any transaction. It does not violate
this principle when all of the following hold:

- A first, short transaction makes the deletion's checks — existence, in use, the refusals the
  operation answers — and changes nothing.
- The node-local state is removed after it, on the node that holds it, under the same bounds as any
  external step (Article III). No transaction is open across it.
- A second transaction deletes the record and makes the checks again. A refusal there is answered as
  a refusal.
- If the removal fails, or the second transaction refuses or fails, the node-local state is applied
  again from the records, which still hold it, by the request or, failing that, by the
  reconciliation loop within one interval; the request answers as one transaction would have: an
  error or the refusal, nothing deleted.

**Rationale**: a deleted record cannot be put back compare-and-set the way a changed one can — its
dependants went with it. Keeping the record until its state is gone makes the record itself the
undo, and the loop already rebuilds state from records. State on nodes other than the one that holds
it is removed by their loop, as for any change.

### III. Fail-Fast Design
External dependency failures return immediately (< 1 second timeouts).
- libvirt connection failures: 1 second timeout
- Ceph operations: 1 second timeout
- Database queries: connection pool exhaustion returns immediately
- Network namespace operations: fail fast if Linux capabilities missing

**Never**: Retry loops, exponential backoff, or delayed error responses. User gets immediate feedback.

**Permitted exception — bounded lock waits** (added in v1.3.0). Waiting for a database lock that
another request holds is not an external dependency failure, and does not violate this principle when
it is bounded:

- PostgreSQL row and advisory lock waits are unchanged.
- On SQLite, a writer waits for the database's single write lock through the driver's busy timeout,
  which MUST NOT exceed 5 seconds. The driver's internal sleep-and-retry while it waits is the lock
  wait itself, not an application retry loop.
- Lightstack itself MUST NOT retry a failed statement or transaction. A failure the wait cannot
  cure — SQLite's `SQLITE_BUSY_SNAPSHOT`, a read made stale by another writer — is prevented by taking
  the write lock when the transaction begins, not by retrying.

**Rationale**: SQLite serializes writers. Without a bounded wait, every concurrent write would fail at
once; with an unbounded one, a stuck writer would hang every request. Five seconds is far above the
milliseconds a write transaction takes once no transaction spans external work (Article II).

**Permitted exception — re-establishing a dependency in the background** (added in v1.5.0). A
background loop that restores the process's own connection to an external dependency, or completes a
one-time preparation that depends on it, does not violate this principle when all of the following
hold:

- No request waits on the loop. While the dependency is unreachable or the preparation incomplete, a
  request that needs it fails at once, as it would without the loop. The request may make at most one
  attempt of its own — or wait for one already running — within the dependency's bound.
- Every attempt, the loop's and a request's, is bounded as the dependency's calls are: 1 second for
  libvirt.
- The pause between the loop's attempts is capped — 1 to 5 seconds for libvirt — and the loop stops
  when the process does.
- The loop carries no queue, no job records and no per-request state, and accepts no work from a
  request.

**Rationale**: the libvirt reconnect loop shipped with `6ed30f7` (2026-09-24) — without it a libvirtd
restart left real mode dead until the pod was restarted by hand — contradicted "Never: retry loops,
exponential backoff", and no spec or plan recorded it. SPEC-031 extends it to the first connection and
to the console socket directory preparation, which real-mode readiness waits for: a retry driven only
by guest starts would deadlock, since no guest start reaches a pod that is not Ready. What the article
protects is unchanged: a request still gets immediate feedback.

### IV. Multi-Mode Architecture
Every service supports stub mode (development) and real mode (production).
- **Stub mode**: Returns fake data, no external dependencies, safe on macOS
- **Real mode**: Full implementation with libvirt/Ceph/iptables, requires Linux
- **Mode selection**: the configuration chooses the mode; an unset mode defaults to stub
- **Mode detection**: check the configured mode (`svc.libvirtMode == "stub"`,
  `svc.networkingMode == "stub"`). A nil `svc.vmManager` means no hypervisor was wired in (stub-mode
  tests); it never stands for real mode
- **No runtime fallback**: a configured real mode never falls back to stub. An unreachable dependency
  is an outage — the operations that need it fail as they do when it is lost later — never fake data

**Requirement**: All features must work in stub mode for development/testing without Linux.

**Rationale** (v1.5.0): read at runtime, "default to stub mode when dependencies unavailable" was how a
real-mode deployment whose libvirt was unreachable at startup reported servers `ACTIVE` with no guest
behind them, while the console path already treated the same state as an outage (SPEC-031). Stub mode
stays the default when no mode is configured, which is what the rule was for.

### V. Project Isolation
All resources scoped by `project_id` from JWT token.
- Database queries auto-filter by project_id
- Network isolation through one bridge per network, router and DHCP namespaces on the network node,
  and per-port firewall chains (SPEC-033); there are no per-project namespaces
- No cross-project resource access without explicit admin role check
- JWT contains: user_id, project_id, roles

### VI. Single Binary Deployment
Lightstack runs as one small, self-contained binary, including the embedded SQLite driver, with
embedded services.
- All six services (Keystone, Nova, Neutron, Cinder, Glance, Metadata) in cmd/lightstack/main.go
- Shared database connection pool — PostgreSQL, or one embedded SQLite file, chosen by the database
  URL
- Shared auth middleware (JWT validation)
- Shared logging middleware (structured JSON)

SQLite serves a single node. A deployment with several Lightstack nodes — multi-node networking or
replicas — MUST use PostgreSQL, and the binary refuses SQLite in multi-node mode.

**No**: Microservices, service meshes, or separate processes per service.

## Known Divergences from Upstream

Every deliberate divergence permitted by Article I's exception clause, with the requirement that
records it. **This list is exhaustive by construction**: a divergence absent from it is either a
defect or an undocumented departure, and both are bugs.

| # | Divergence | Upstream behaviour | Why permitted | Recorded as |
|---|---|---|---|---|
| 1 | A compute microversion header that does not parse is treated as no negotiation; the request succeeds | `400 Bad Request` | Refusing would turn requests that succeed today into failures, for no compatibility gain — no client sends a malformed header deliberately | SPEC-025 A-006 (`internal/nova/microversion.go`); restated as SPEC-025-followup FR-041a |
| 2 | A request with **no** compute version header resolves to the advertised **maximum** microversion | The advertised **minimum** is assumed | Adopting upstream's default would remove behaviour from every existing caller in a single release | SPEC-025-followup FR-040a |
| 3 | A top-level domain-scoped token request is refused with `400` naming the scope | Domain-scoped tokens are issued | Lightstack's role assignments bind a user to a role *within a project*, so there is no domain-level grant a domain-scoped token could authorize | SPEC-023 (`internal/keystone/handlers.go`) |
| 4 | Five server-list filter parameters (`host`, `hostname`, `availability_zone`, `tags`, and `ip` until its condition is met) are refused with `400` naming the filter | `host` and `hostname` are honoured for administrators and **silently ignored** for other callers; the rest are honoured | The product records none of those attributes, so honouring is impossible; and both compatible alternatives are silent — an empty list reads as a fact about the deployment, an ignored filter is the defect being repaired | SPEC-025-followup FR-004, bounded by FR-004a |
| 5 | An administrator's `addSecurityGroup` / `removeSecurityGroup` on another project's server resolves a group **name** in the server's project. (Ids follow upstream: an administrator may name any project's group by id, in either API.) | A name resolves in the caller's own project | Matching upstream would break callers that work today: administrators adding a tenant's group to the tenant's server by name succeed now, and upstream's rule would refuse them | SPEC-033 FR-004 |
| 6 | An image import with the `web-download` method answers `202` once the fetch has ended: the image is `active`, or back in `queued` after a failed fetch. The request lasts as long as the fetch | `202` at once; a background task fetches, and the image reads `importing` meanwhile | Not implementable here: a background fetch is an async worker, which Article II forbids, so the fetch can only run inside the request. Never silent: the answer arrives with the image already `active` or `queued`, which the client reads | SPEC-038 FR-021 |
| 7 | An image import with the `web-download` method, and an `import` task's `import_from`, refuse a host — named, resolved or a redirect's target — that is an unspecified address (`0.0.0.0`, `::`, IPv4-mapped included), with `400` and the filter's message | Accepted: the filter refuses loopback and link-local addresses only, and the fetch then connects to the local host | Security ground: upstream's filter exists to keep imports off the local host (it refuses loopback), and on Linux a connection to an unspecified address reaches it, so matching upstream leaves that rule's attack open. Never silent: `400` naming the URI, as for any filtered source | SPEC-038 FR-022 |
| 8 | An image a stopped process left in `saving` or `importing` is set to `killed` by its node's sweep, within two minutes; deleting it reclaims its data | The image stays in `saving` or `importing` until an operator deletes it; upstream has no correction | Not implementable here: a row left in a transitional state by a stopped process breaks Article II's reservation exception (limit 4), which requires its node to set it to its failed state. Never silent: the client reads `killed`, upstream's own status for an image whose upload failed | SPEC-038 FR-020 |

**Entry 2 is the cautionary one.** It predates every feature that has examined it, was not introduced
by any decision anyone recorded, and was found only when a later feature's research read upstream's
microversion guide directly. It also *caps* what a microversion gate can achieve — with no header
resolving to the maximum, a gate only ever affects a client that negotiates explicitly. An
undocumented divergence does not merely go unfixed; it silently bounds the value of later work.

## Technology Constraints

### OpenStack Version Targeting
- **Target**: the two newest stable OpenStack releases. The configuration setting `api_version`
  selects one: `actual` (the newest) or `previous` (the one before it).
- **API Versions**: every service's versions, microversion ranges and Network extensions, per
  release, live in the version table, `internal/apiversion`, and nowhere else. Each service receives
  the selected entry from its constructor; no handler holds a version value.
- **A newer release**: adopting it swaps the two entries' names and writes the new release into
  `actual`; the oldest leaves the table.

### Required Dependencies
- **Database**: PostgreSQL 14+, or SQLite embedded through `modernc.org/sqlite` (pure Go, no cgo) for
  single-node deployments — chosen by the database URL scheme. golang-migrate migrates both from the
  one `migrations/` folder.
- **Language**: Go 1.26+ (stdlib + minimal external deps; the embedded SQLite driver requires 1.26)
- **Real Mode** (Linux only):
  - libvirt + KVM (github.com/digitalocean/go-libvirt)
  - netlink (github.com/vishvananda/netlink)
  - iptables, ip6tables and their `-save`/`-restore`, and iproute2's `ip`, run as commands with a
    one-second bound (no Go binding; SPEC-033 removed github.com/coreos/go-iptables)
  - Optional: Ceph RBD (github.com/ceph/go-ceph), S3 (AWS SDK v2)

### Forbidden Patterns
- **No message queues**: RabbitMQ, Kafka, Redis streams
- **No async workers**: Celery, background job processors, or any loop an API response waits on
  (stateless reconciliation loops — including those that make node-local state match the record,
  re-asserting and removing it — and the correction of interrupted reservations — at startup and by a
  periodic pass — are permitted, see Article II; so is re-establishing a dependency in the
  background, see Article III)
- **No state machines**: Conductor-style workflows
- **No service discovery**: Consul, etcd (services on fixed ports)
- **No container orchestration required**: Runs standalone or in Docker Compose

## Development Workflow

### Test-First Development
When implementing new features:
1. **Write contract tests first** - Use OpenStack clients (gophercloud, openstackclient)
2. **Get approval** - Review test strategy with user
3. **Confirm RED** - Tests must fail initially
4. **Implement** - Write code to make tests pass (GREEN)
5. **Refactor** - Clean up while keeping tests green

Integration tests in `test/` directory use bash + OpenStack CLI for end-to-end validation.

### Backwards Compatibility
- All API endpoints maintain OpenStack API compatibility
- Breaking API changes require OpenStack microversion bumps
- Horizon dashboard compatibility tested in `test/horizon_compat_test.sh`
- Database migrations must be reversible (up/down migrations)

### Security Requirements
- JWT secrets MUST be changed in production (config/lightstack.yaml)
- Database passwords via environment variables in production
- Token TTL default: 24 hours (configurable)
- bcrypt for password hashing (no plaintext passwords in database)

## Quality Gates

### Before Merge
- [ ] OpenStack CLI compatibility verified (openstack server create, etc.)
- [ ] Horizon dashboard tested (if UI-affecting changes)
- [ ] Contract tests pass (test/contract/ or test/integration_test.sh)
- [ ] Both stub and real modes tested (if applicable)
- [ ] Database migrations applied successfully (up and down) on both backends — PostgreSQL and SQLite
- [ ] Both database backends exercised (unit tests and contract suite) when a change touches SQL or
  the schema
- [ ] No hardcoded credentials or secrets

### Performance Standards
- API response time: < 100ms for metadata operations
- Fail-fast timeouts: 1 second for external dependencies
- Database connection pool: 20 connections default
- VM creation: Complete within 10 seconds (real mode)

## Governance

This constitution supersedes all other development practices. When in conflict:
1. **OpenStack API compatibility** always wins
2. **Simplicity** over performance optimization
3. **Synchronous operations** over async complexity
4. **Fail-fast** over retry resilience

Amendments require:
- Documentation of rationale
- User approval for breaking changes
- Migration plan for existing deployments

## Amendment Log

### v2.1.0 — 2026-12-17, refined 2026-12-21 — a security ground for necessity; register entries 6, 7 and 8 (Article I); a live process's failed removal (Article II)

**Rationale**: SPEC-038 (cloud-storage#678) makes the `web-download` image import fetch its source;
until then it marked the image `active` without data. Upstream answers the import with `202` at once
and fetches in a background task. Lightstack cannot: a background fetch is an async worker
(Article II, Forbidden Patterns). The fetch runs inside the request, and the `202` comes when it has
ended. A client sees the difference, so it is a divergence, and Article I's exception requires it in
the register (entry 6).

The same import's filter refuses loopback and link-local destinations, as upstream's, to keep the
fetch off the local host. Upstream accepts an unspecified address (`0.0.0.0`, `::`), and on Linux a
connection to one reaches the local host: upstream's own rule is bypassed. Refusing it is a
divergence no existing ground admitted — it is neither unimplementable nor a break for callers —
so the necessity limit gains a third ground, narrowly: an attack a rule of upstream's own exists to
stop, left open by a gap in upstream's implementation of that rule (entry 7).

The same feature has the node that claimed an image for an upload or import set it to `killed` when the
claiming process stopped, as Article II's reservation exception requires (limit 4). Upstream has no such
correction: the image stays in `saving` or `importing` until an operator deletes it. A client sees
`killed` instead, so it is a divergence (entry 8).

Refined 2026-12-21: the request that claimed an image undoes its own claim when its write fails, but
that undo is a database write and can fail too — a write lock held past the bounded wait, an outage.
The reservation then stays held by a process that is alive, so the fourth limit, written for a process
that stopped, never reaches it, and the image refuses every retry until the process restarts. The
pass now completes such a removal once no request of the process holds the reservation; a request
holds it from before its claim until it returns, so the pass never takes a live operation for a
leftover. Its stateless character is kept: what it reads is the records and the process's own set of
running requests, and it accepts no work.

**Scope**: MINOR. Necessity gains one ground; the other three limits are unchanged, and a security
divergence still has to be recorded as a requirement, enumerated and visible. Entry 6: upstream's
behaviour is not implementable under Article II; recorded as SPEC-038 FR-021; narrow (one import
method's answer timing; status, body and end state are upstream's); never silent (the client reads
the image already `active` or `queued`). Entry 7: the security ground; recorded as SPEC-038 FR-022;
narrow (two addresses, IPv4-mapped included, for one import method and one task type); never silent
(`400` with the filter's message). Entry 8: upstream's behaviour is not implementable under Article
II; recorded as SPEC-038 FR-020; narrow (images left in two transitional states by a stopped process);
never silent (the client reads `killed`).

**Migration plan**: none for deployments. `docs/UPGRADING.md` states that a `web-download` import
answers once the image is imported and refuses unspecified addresses.

### v2.0.0 — 2026-12-15 — the two newest stable OpenStack releases, selected by `api_version` (Article I)

**Rationale**: SPEC-036 (cloud-storage#673, epic #672) has Lightstack serve either of the two newest
stable OpenStack releases, 2026.2 Hibiscus and 2026.1 Gazpacho today, chosen by the setting
`api_version`, with every advertised version read from one per-release table. Article I named one
release, Flamingo (2025.2), and Technology Constraints listed its per-service versions. Both stopped
describing the product: it no longer targets Flamingo, and the versions it advertises now live in the
table, where a list in this document would drift from them.

**Scope**: a redefinition of a NON-NEGOTIABLE article's subject, hence MAJOR: something compliant with
Flamingo is not thereby compliant with Hibiscus. The rules themselves — endpoints, Horizon, the CLI,
response shapes, microversion ranges — are unchanged, and now follow the selected release. The
verification requirement and the Known Divergences register are unchanged.

**Migration plan**: `docs/UPGRADING.md`, "OpenStack release: `api_version`". A configuration without
the setting serves `actual`; switching needs no migration, because the database is the same for both
values. Each service's own values for Hibiscus and Gazpacho arrive with that service's child ticket
of epic #672; until then both entries hold the values Lightstack advertised before.

### v1.6.0 — 2026-11-17, refined 2026-11-18 and 2026-11-20, editorially 2026-11-24 — a change undone when its external work fails; a removal applied before its record goes; loops that make node-local state match the record (Article II); register entry 5 (Article I)

**Rationale**: SPEC-033 (cloud-storage#579) makes security-group membership reach the ports and the
firewall built from them. Its analysis found the plan justifying two departures from Article II
instead of amending it, the pattern v1.2.0 named as insufficient:

- A membership change stores rows and then rebuilds the node's firewall, which no transaction can
  hold. The reservation exception covers that shape only with a transitional row counted against
  limits; a membership row has no limit and no state between before and after that any reader uses.
- The network reconciler, the loop v1.1.0 was written for, re-asserts the firewall from the database.
  The exception's text spoke of correcting the record, and of drift the product did not cause, while
  the feature relies on the loop for the nodes that did not serve a change, for a request whose
  process stopped after storing its change, and for a node whose own undo failed after the request
  had already answered with an error.

The same analysis found a divergence from upstream recorded in the spec but missing from the
register: a security group resolves only in the project it applies to, administrators included.

A second analysis of SPEC-033 on 2026-11-18, before the amendment reached `main`, found its first
draft too narrow in one place and silent in two:

- It excluded every operation that creates or removes a record. A rule added to a group, a floating
  IP created on a port and a network created with its bridge all create records whose node-local
  state is derived from them alone, exactly as membership is. The line that matters is whether the
  loop can rebuild the external result from the record, not whether a row comes into being.
- It promised that the loop brings the nodes that did not serve a change into line, which for a
  removal means removing state no record holds any more. The loop only re-asserted.
- It added the rule that a request applies its node-local change before answering, or fails and
  undoes it, and recorded only two request paths that do not yet comply. There are more.

**Scope**: clarification and extension, not relaxation. The new exception is narrower than the
reservation: it applies only to records whose node-local state the loop derives from them alone, and
it requires a compare-and-set undo, a one-second bound on every external step and wait, and the answer
the single-transaction form would have given. The loop exception's wording now matches the component
it was written for: it re-asserts and removes, removing only what it can recognise as its own. Its
limits are unchanged, and the three cases it gains are ones no request can reach without a queue.

**Migration plan**: no deployment change. The network reconciler already re-asserts node-local state
and already removes bridges and DHCP of deleted networks; SPEC-033 extends the removal to floating-IP
NAT and filters. Register entry 5 records behaviour already on `main` for names; it first extended the
same rule to ids and the port API, and on 2026-11-20 was narrowed back to names (SPEC-033 R52).

**Refined 2026-11-20** (SPEC-033 round 2, before reaching `main`): SPEC-033 moved one network node
into place, holding every router namespace, and a firewall on every port, on the node its TAP is on.
A request served elsewhere could no longer apply its change "on the node that serves it". The request
rule now names the node that holds the state, asked through a synchronous, bounded call — a request,
not a queue: no retry, no record, no worker. Deletions gained their own exception, because a deleted
record cannot be restored compare-and-set; removing the state first keeps the record as the undo.
Every Neutron request path that logged a failed
node-local step and answered success — network, subnet and DHCP changes, routers with their
interfaces and gateways, port forwarding, port creation's FDB and eBPF steps, port and instance-port
teardown, the LS-SG chains, network creation's undo — is brought in line by the same feature (FR-045),
so this amendment names no departure. No deployment exists; the layout change is a clean break.
Article V's network-isolation bullet, which described per-project namespaces that no longer exist,
names the layout instead: one bridge per network, router and DHCP namespaces on the network node, and
per-port firewall chains. Its rules are unchanged; it records what isolates projects.

**Editorial refinement 2026-11-24** (SPEC-033 T232, before reaching `main`): Required Dependencies
named `github.com/coreos/go-iptables`, which SPEC-033 removed from `go.mod`. They now name iptables,
ip6tables and their `-save`/`-restore`, and iproute2's `ip`, run as commands with a one-second bound.
No principle, rule or limit changes.

### v1.5.0 — 2026-11-06 — re-establishing a dependency in the background (Article III); no runtime fallback to stub (Article IV)

**Rationale**: SPEC-031 (cloud-storage#630) found two places where the text no longer described the
product, or would have forbidden its fix:

- Article III forbids "retry loops, exponential backoff", yet `main` has re-dialed libvirt in the
  background with a 1-to-5-second backoff since `6ed30f7` (2026-09-24), and no spec or plan recorded
  it. SPEC-031 needs the same loop for the first connection and for the console socket directory
  preparation, because real-mode readiness waits for that preparation and no guest start can reach a
  pod that is not Ready.
- Article IV's "default to stub mode when dependencies unavailable", read at runtime, is exactly how a
  real-mode deployment with an unreachable libvirt reported servers `ACTIVE` with no guest behind
  them. SPEC-031 FR-019 removes that path.

**Scope**: an exception with four limits, as v1.1.0 and v1.3.0 added theirs: no request waits on the
loop, every attempt keeps the dependency's bound, the pause is capped, and the loop takes no work.
Article IV is restated to its original intent — stub when no mode is configured — and its runtime
reading is ruled out. Neither change relaxes what a request experiences.

**Migration plan**: none for the constitution itself. The reconnect loop has already shipped. SPEC-031
ships the first-connection and preparation retries and ends the runtime fallback; its
`docs/UPGRADING.md` notes (FR-024) cover what an existing real-mode deployment will notice.
(Those notes were removed when UPGRADING.md became one section per release and v0.7.0 a fresh
install; CHANGELOG.md summarises the change, and docs/CONFIGURATION.md and the chart README
describe the behaviour.)

### v1.4.0 — 2026-11-04 — correcting interrupted reservations: a periodic pass, reclaim on delete (Article II)

**Rationale**: SPEC-028's review found two ways in which the reservation exception's fourth limit no
longer described a safe implementation. A correction run only at startup misses a process that
crashed moments before the restart: its liveness signal is still fresh, so it cannot yet be told
from a live process sharing the node, and nothing would revisit it — its reservation would stay
`creating` until the next restart. And a correction that reclaims the partial result can remove it
from under a live process whose liveness signal only lapsed — a database outage, a paused process —
while that process is still building it. Upstream Cinder's own cleanup sets such a resource to
`error` and leaves its backing to the delete (`cinder/volume/manager.py`, `_do_cleanup`).

**Scope**: when the correction may run widens to a periodic pass, bounded as the v1.1.0
reconciliation-loop exception bounds such loops: no queue, no job records, no per-request state, and
no work accepted from a request. What the correction may do narrows: it sets the row to `error` and
removes no external result. The other three limits are unchanged.

**Migration plan**: none required. SPEC-028, which introduced the exception, is not yet released; its
plan's Constitution Check cites the amended limit.

### v1.3.0 — 2026-10-12 — SQLite as a second database; reservations and bounded lock waits (Articles II, III, VI)

**Rationale**: SPEC-028 (cloud-storage#598, part 1 of #595) adds SQLite as an opt-in alternative to
PostgreSQL for single-node deployments. Its analysis found the plan contradicting the constitution in
three places, each justified in the plan rather than amended — the pattern v1.2.0 already named as
insufficient:

- Article VI and the Technology Constraints named PostgreSQL as the only database, and a binary size
  the build had already outgrown (47.0 MB stripped before SQLite).
- Article II required an operation's database updates in one transaction, while volume and snapshot
  creation must not hold a transaction across a storage call — on SQLite that would hold the whole
  database's write lock for an image copy.
- Article III forbade retry loops, backoff and delayed errors, while SQLite's busy timeout is a
  bounded, internal sleep-and-retry for the write lock.

**Scope**: clarification and extension, not relaxation. PostgreSQL stays the default, and every
existing rule keeps its force. Both exceptions are bounded by explicit limits — the reservation by its
four conditions, the lock wait by 5 seconds and the ban on application retries.

**Migration plan**: none required. PostgreSQL deployments see no change. SPEC-028 implements the
exceptions, and its plan's Constitution Check cites them.

### v1.2.0 — 2026-09-02 — bounded deliberate divergence permitted (Article I)

**Rationale**: Article I stated that Lightstack MUST maintain 100% API compatibility, while code already
merged to `main` diverged from upstream in three places — a tolerated malformed microversion header
(SPEC-025), a missing version header resolving to the maximum rather than the minimum (origin
unrecorded, found during SPEC-025-followup research), and a refused domain-scoped token request
(SPEC-023). A fourth was proposed by SPEC-025-followup FR-004. The principle was describing a rule
the project had already, deliberately, departed from — the same situation Article II was in before
v1.1.0 — and every feature was left re-justifying the departure in its own plan. An analysis pass
rated that a CRITICAL conflict, correctly: a plan's tradeoff table is not an amendment.

**Scope**: clarification, not relaxation. The four limits are deliberately hard to satisfy —
necessity, recorded as a requirement, narrow and enumerated, and never silent. The fourth limit is
the load-bearing one: it is what separates a divergence from the class of defect this project has
repeatedly had to repair, where a success status was returned over a discarded intent. Divergence
for convenience remains forbidden, and the compatibility target is unchanged.

**Migration plan**: none required. No behaviour changes. Three shipped divergences stop being
undocumented deviations and are entered in the new register; the fourth is permitted on the same
terms. Future divergences require a register entry, which is the enforcement mechanism.

### v1.1.0 — 2026-08-31 — stateless reconciliation loops permitted (Article II)

**Rationale**: the Forbidden Patterns list read as prohibiting any background loop, which conflicted
with code already merged to `main` — the real-mode network-state reconciler (SPEC-009,
`internal/neutron/reconciler.go`), started from `cmd/lightstack/main.go`. It is not an async worker in
the sense the principle guards against: no queue, and no API response waits on it. The principle was
describing a rule the project had already, deliberately, departed from. Rather than leave every future
feature to re-justify the same deviation, the exception is now stated once, with its limits.

**Scope**: clarification, not relaxation. Deferring request work to a background loop is still
forbidden, and the synchronous-operations rule for API operations is unchanged.

**Migration plan**: none required. No behaviour changes. One shipped component stops being a deviation,
and SPEC-025's compute state reconciler and action-history reclamation are permitted on the same terms.

**Version**: 2.1.0 | **Ratified**: 2026-03-13 | **Last Amended**: 2026-12-21

# Implementation Plan: Image — API of the actual and previous OpenStack release

**Branch**: `feature/678` | **Date**: 2026-12-17 | **Spec**: [spec.md](spec.md)
**Input**: Feature specification from `docs/specs/038-image-release-api/spec.md`
(cobaltcore-dev/cloud-storage#678, epic #672)

## Summary

Image goes from one advertised version (`v2.9`) to upstream's lists, and takes the release changes and
the clarified fixes with it:

1. **The entry.** `apiversion.Image` holds the version list in upstream's order, with three flags
   that `actual` sets and `previous` does not: cache maintenance, store preference, and
   disconnect-is-client-error. `GET /v2` names `Current()`, wherever it sits (R1, R2).
2. **Routes.** Seven Lightstack-only routes move to upstream's paths (`/v2/cache…`, `/v2/info/…`),
   and `POST …/stage` goes. The old paths' answers then come from gin's router itself. `actual` adds
   `POST /v2/cache/clean`, `POST /v2/cache/prune` and `GET /v2/cache/nodes/{id}` (R3).
3. **Cache API.** Upstream's bodies over the existing `cached_at` record: epoch-second times, `hits`
   0, an empty queue. Clean, prune and clear are serialized by one advisory lock (R4, R5).
4. **Stores.** `ImageStore.Stores()` derives the store ids from the mode. Discovery and `prefer` read
   it. One download loop serves both the default order and a preferred one (R6, R7).
5. **Disconnect.** A body read error during upload or stage is a client disconnect: `400` under
   `actual`, today's answer under `previous`. The image goes back to `queued` either way (R8).
6. **`web-download`, both values.** It fetches the image within the request through a pinned,
   filtered HTTP client that asks for no compression and stops at 10 GiB, and stores it through the
   upload path. It answers `202` when the fetch has ended, with the server's write deadline lifted for
   that one request (FR-021, constitution register entry 6). It ends `active`, or back in `queued` with
   nothing stored. `import_from` in `POST /v2/tasks` gets the same URI rules (R9–R11).
7. **Interrupted writes, both values.** Block Storage's reservation-owner registry moves into a
   shared package, `internal/reservation`, used by Block Storage and Image. Images record which node
   and process hold them in `saving` or `importing`. Image's sweep sets an image whose process
   stopped to `killed`, upstream's failed-upload status; deleting it reclaims its data (FR-020,
   R12).

**Size**:
- `apiversion`: one type, the two entries;
- `reservation` (new package): the owner registry moved out of `cinder`, plus the sweep runner;
- `cinder`: constructor and sweep read the shared owner; its own registry code goes;
- `glance`: routes, 1 rewritten handler file (`cache.go`), 2 new (`web_download.go`, `sweep.go`),
  the download/upload/stage/import/task handlers, the shared claim/finalise/undo;
- `pkg/storage`: `Stores()`, `DownloadImageFrom`, a table-driven constructor seam;
- `common`: `RoleService`; `cmd/lightstack/main.go`: one owner, both sweeps;
- one migration fragment pair (`images.reserved_by`, `reserved_owner`);
- about 12 new unit-test files, 6 contract-test files;
- 5 docs and the constitution (v2.1.0: security ground, register entries 6, 7 and 8).

No new module, no new setting.

## Technical Context

**Language/Version**: Go 1.27.3 (`go.mod`). Markdown.
**Primary Dependencies**: gin v1.12.0 (static-over-parameter routes, `Allow` on 405); stdlib
`net/http`, `net/netip`, `net` (the import client and filter), `crypto/md5`; `internal/database`
over pgx and `modernc.org/sqlite`; gophercloud v1.14.1 for contract tests (`imageimport.Get`,
`imagedata.Stage`). **No new module.**
**Storage**: PostgreSQL or SQLite. One fragment pair adds `images.reserved_by` and
`images.reserved_owner` (`text`, nullable, as on `volumes`); the table count stays 78.
`images.cached_at`, `size_bytes` and `status` already exist; `importing` is a new value of the
free-text `status`.
**Testing**: `go test` on both backends via `LIGHTSTACK_TEST_DB_URL`. Per-release tests iterate
`apiversiontest.Entries`. Web-download tests run against `httptest` servers, admitted through the
filter's `allowedHosts`/`allowedPorts` seam (R10). Contract tests read expectations from the entry
`LIGHTSTACK_API_VERSION` selects, and CI runs each contract job once per value (SPEC-036).
**Target Platform**: Linux server. Stub mode covers everything except a real `prefer` across two
stores and an internet `web-download` (quickstart §6–7, host testing).
**Project Type**: single Go binary (web service).
**Performance Goals**: no new per-request query on any existing path. Prune and clean read only
cached images.
**Constraints**:
- nothing selected by the setting's name (FR-017): handlers read `svc.release.Image`;
- no transaction across the fetch or the store write (Article II, SQLite);
- 1 s bounds on the import client's dial, TLS handshake and response headers (Article III); the
  write deadline lifted only on the `web-download` request (FR-021);
- one liveness registry per process (`reservation_owners`), not one per service;
- SQL inside `TestSQLConstructs`' set (`= ANY($1)`, `SUM`, `pg_advisory_xact_lock` via
  `database.AdvisoryLock`).

**Scale/Scope**:
- new:
  - `internal/reservation/owner.go` (+ `owner_test.go`, moved from `internal/cinder`);
  - `internal/glance/web_download.go`: filter, import client, fetch;
  - `internal/glance/sweep.go`: the interrupted-write sweep;
  - `migrations/next/<ts>-678-image-data-claim.{postgres,sqlite}.{up,down}.sql`;
  - unit tests in `internal/glance/`: `routes_test.go`, `cache_api_test.go`, `stores_test.go`,
    `download_prefer_test.go`, `upload_disconnect_test.go`, `web_download_filter_test.go`,
    `web_download_test.go`, `tasks_import_from_test.go`, `sweep_db_test.go`;
  - `pkg/storage/image_store_order_test.go`;
  - contract tests
    `test/contract/glance/{cache_maintenance,release_paths,web_download,upload_disconnect}_test.go`.
- changed, production:
  - `internal/apiversion/{apiversion.go,table.go}`;
  - `internal/glance/images.go`: `NewService` (owner parameter), `RegisterRoutes`, `GetVersionV2`,
    `UploadImageData`, `DownloadImageData`; `activateUploadedImage` becomes the shared finalise beside
    the shared claim and undo;
  - `internal/glance/cache.go`: rewritten to upstream's calls, plus clean, prune and nodes;
  - `internal/glance/import.go`: `StageImageData` (disconnect), `ImportImage` (dispatch to
    web-download), `GetImageImportInfo` → `/v2/info/import`;
  - `internal/glance/tasks.go`: `CreateTask` (`import_from`), `ListStores` → `/v2/info/stores`,
    `GetStoresInfo` → `GetStoresDetail` at `/v2/info/stores/detail`;
  - `pkg/storage/image_store.go`: `Stores()`, `DownloadImageFrom`, `DownloadImage` delegating;
  - `internal/cinder/`: `NewService` takes the owner; `sweep.go` reads it;
    `reservation_owner.go` goes;
  - `cmd/lightstack/main.go`: one owner, registered and heartbeating before the startup pass
    (`owner.Sweep` with both sweeps); `owner.RunSweeps` with both; stop on shutdown;
  - `internal/common/roles.go`: `RoleService`.
- changed, tests:
  - `internal/apiversion/apiversion_test.go`, `apiversiontest/{documents,synthetic}.go`;
  - `internal/glance/version_documents_test.go`; `upload_authz_test.go` (its cache test moves to
    `cache_api_test.go`);
  - the 18 `cinder.NewService` test call sites and the 7 `glance.NewService` ones (owner argument);
    Cinder's owner tests move to `internal/reservation`;
  - `test/contract/glance/{cache,import,tasks}_test.go` → new paths; `test/quick_test.sh` (version
    list, `/v2/info/import`).
- docs: `docs/compatibility/OPENSTACK_COMPATIBILITY_REPORT.md`, `docs/UPGRADING.md`,
  `docs/blueprint.md`, `docs/testing/BLUEPRINT_TEST_COVERAGE.md`, `CLAUDE.md`; constitution v2.1.0
  (register entry 6), already applied.

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| Article / gate | Verdict | Note |
|---|---|---|
| I. API compatibility (two newest releases, `api_version`) | PASS | Every behaviour is upstream's for its release, read from source. The seven moved paths and the refused `POST …/stage` *remove* Lightstack-only surface. Three divergences a client can see, all meeting the four limits and all in the register (constitution v2.1.0): `web-download` answers `202` after the fetch, not before it (entry 6, FR-021); image imports refuse `0.0.0.0` and `::`, which upstream accepts and Linux connects to the local host (entry 7, FR-022, under the security ground v2.1.0 adds to the necessity limit); an image a stopped process left mid-write becomes `killed`, where upstream leaves it stuck (entry 8, FR-020, required by Article II). Two differences carry no client contract. **Allow order**: gin's tree order, where upstream writes a fixed string; RFC 9110 lists are unordered. **Disconnect status under `previous`**: today's answer instead of Gazpacho's uWSGI-specific `500`; no client receives it (spec Assumptions). |
| II. Synchronous operations | PASS | `web-download` completes inside the request: the `202` comes after the image is `active` or back in `queued` (R9). Upload and `web-download` hold the image in `saving`/`importing` between two short updates around the store write, with no transaction across it: the reservation exception's first three limits. The fourth holds now too, as written: the claim records node and process; the node's sweep sets an image whose process stopped to its failed state, `killed`, at start and every stale window, never touching a live owner's claim; its partial data is reclaimed when the image is deleted (FR-020, R12). An undo whose own reset failed leaves a live process's claim that no request holds; the same pass returns it to `queued`, never touching a claim a request holds (limit 4 as refined in v2.1.0). The sweep accepts no work and no request waits on it. |
| III. Fail-fast | PASS | The import client fails in 1 s at dial, TLS and first byte, with no retry. A failed fetch answers at once and the image returns to `queued`. The body as a whole streams unbounded in time, as the S3 transport's body does, but every wait for its next bytes is bounded at 1 s (FR-021). The undo's reset waits as long as the database's bounded lock wait (`database.LockWait`), not less, and is never retried in the request. |
| IV. Multi-mode | PASS | Everything works in stub mode, whose single store is `local`. Real-mode-only parts (`local,s3` `prefer`, an internet fetch) are quickstart and host-test items. |
| V. Project isolation | PASS | `web-download` looks the image up in the caller's project. The per-image cache calls use the caller's visibility before the admin check (`404` before `403`, upstream's order). Store detail is admin or service. |
| VI. Single binary | PASS | No new artefact, no new module. One liveness registry per process, shared by the services that reserve. |
| Forbidden patterns | PASS | No queue, no background fetch, no global handle (the entry arrives by constructor; the test seam is a `Service` field). |
| Security | PASS | The SSRF rules are upstream's: scheme and port lists, standard-notation IPs only, loopback and link-local refused, every redirect checked, every connection pinned, no environment proxy. Unspecified addresses are refused as well (FR-022), closing the path to the local host upstream leaves open. The size cap applies with or without `Content-Length`. No transfer decoding: the stored bytes are the bytes sent. |
| Test-first (NON-NEGOTIABLE) | PASS | RED, in order, each phase closed by the user's review of the test strategy (constitution workflow step 2): table, owner registry and sweep; documents; routes and old paths; cache API; stores and `prefer`; disconnect; filter, then `web-download`; `import_from`; contract tests. Each test fails before its code exists. |
| Database rules | PASS | One fragment pair, never a numbered file; up and down on both backends (`TestMigrationsRoundTrip`, `TestSchemaParity`). SQL in PostgreSQL syntax within the translated set. No transaction across storage, HTTP or the store write. |
| Governance | PASS | One amendment, v2.1.0 (MINOR): a security ground in Article I's necessity limit, register entries 6, 7 and 8. `docs/UPGRADING.md` covers the client-visible changes: moved paths, refused `POST` stage, numeric cache times, `web-download` fetching and answering after the fetch, interrupted writes returning to `queued`. |

**Post-design re-check**: unchanged. The design adds:
- one package (`internal/reservation`), made of code that moves out of `cinder`;
- two files (`web_download.go`, `sweep.go`);
- one type (`apiversion.Image`);
- two `ImageStore` methods;
- one role constant;
- two columns.

`DownloadImage` delegates to the new loop, so there is still one download path. Upload and
`web-download` share one claim, one finalise and one undo. Cinder and Glance share one liveness
registry.

## Project Structure

### Documentation (this feature)

```text
docs/specs/038-image-release-api/
├── spec.md
├── plan.md              # this file
├── research.md          # R1–R14
├── data-model.md        # the entry, image states, cache record, stores, import source
├── quickstart.md        # manual verification, both values
├── contracts/
│   └── image-api.md     # versions, cache, discovery, old paths, prefer, disconnect, web-download, tasks
├── checklists/
│   └── requirements.md
└── tasks.md             # next phase
```

### Source Code (repository root)

```text
internal/apiversion/
├── apiversion.go      # + type Image {Versions; CacheMaintenance, StorePreference,
│                      #   DisconnectIsClientError}; Current()
├── table.go           # imageCache, imageMultiStore, imageBase written once; the two lists
└── apiversiontest/    # ImageVersions/ImageV2 over Image; synthetic entry

internal/reservation/  # NEW — Owner (moved from internal/cinder/reservation_owner.go): Register,
│                      #   Heartbeat, Stop, StaleCutoff, PruneStopped; Sweep, RunSweeps
├── owner.go
└── owner_test.go

internal/cinder/       # NewService takes the owner; sweep.go reads it; reservation_owner.go goes

internal/common/roles.go   # + RoleService

internal/glance/
├── images.go          # NewService (owner); RegisterRoutes; GetVersionV2 → Current();
│                      #   UploadImageData (claim, disconnect); DownloadImageData (prefer);
│                      #   claimImageData / finishImageData / abandonImageData
├── cache.go           # ListCache, ClearCache, CacheImage, DeleteCacheEntry;
│                      #   CleanCache, PruneCache, CachedNodes
├── import.go          # StageImageData (disconnect); ImportImage → web-download;
│                      #   GetImageImportInfo at /info/import
├── web_download.go    # NEW — importFilter, import client, importFromWeb, fetchImageData
├── sweep.go           # NEW — SweepInterruptedWrites
└── tasks.go           # CreateTask (import_from); ListStores, GetStoresDetail

pkg/storage/image_store.go   # Stores(); DownloadImageFrom(order); the store table seam

cmd/lightstack/main.go       # one owner; register, heartbeat, owner.Sweep, RunSweeps, stop

migrations/next/<ts>-678-image-data-claim.{postgres,sqlite}.{up,down}.sql   # NEW

test/contract/glance/
├── cache_test.go              # → /v2/cache…
├── import_test.go             # stage with PUT; imageimport.Get
├── tasks_test.go              # → /v2/info/stores
├── cache_maintenance_test.go  # NEW
├── release_paths_test.go      # NEW
├── web_download_test.go       # NEW — refusals
└── upload_disconnect_test.go  # NEW — truncated body over raw TCP
```

**Structure Decision**: the existing single-binary layout. `internal/reservation` exists because two
services now need the same liveness registry; it is code moved out of `cinder`, not new
behaviour. `web_download.go` keeps the filter and the client next to their tests. Everything else
changes in place.

## Design notes

**Routes** (R3):
```go
r.GET("/info/import", svc.GetImageImportInfo)
r.GET("/info/stores", svc.ListStores)
r.GET("/info/stores/detail", svc.GetStoresDetail)
r.GET("/cache", svc.ListCache); r.DELETE("/cache", svc.ClearCache)
r.PUT("/cache/:id", svc.CacheImage); r.DELETE("/cache/:id", svc.DeleteCacheEntry)
if svc.release.Image.CacheMaintenance {
    r.POST("/cache/clean", svc.CleanCache); r.POST("/cache/prune", svc.PruneCache)
    r.GET("/cache/nodes/:id", svc.CachedNodes)
    rejectOtherMethods(r, "/cache/clean", "POST"); rejectOtherMethods(r, "/cache/prune", "POST")
    rejectOtherMethods(r, "/cache/nodes/:id", "GET")
}
```
`rejectOtherMethods` registers GET/PUT/POST/DELETE/PATCH (minus the allowed one) with a handler that
sets `Allow` and sends `common.NewMethodNotAllowedError`.

**Prune** (R4), inside `database.WithTx` + `AdvisoryLock("glance-cache")`:
1. `SELECT id, size_bytes FROM images WHERE cached_at IS NOT NULL ORDER BY cached_at, id`;
2. sum the sizes, and walk from the oldest until `total ≤ 10737418240`, collecting ids;
3. `UPDATE images SET cached_at = NULL WHERE id = ANY($1)`;
4. answer the counts.

Clean: `UPDATE images SET cached_at = NULL WHERE cached_at IS NOT NULL AND status <> 'active'`, under
the same lock. Clear takes the lock too.

**Download** (R7): `order, err := svc.downloadOrder(c)` sits between the visibility lookup and the
`active` check. Under `previous`, or without `prefer`, it returns nil. An unknown store gives
`400 Store '<name>' is not configured.`. Then `svc.imageStore.DownloadImageFrom(ctx, id, w, order)`.

**Disconnect** (R8): a `recordingReader{r io.Reader; err error}` wraps the body; `Read` stores the
first error that is neither `io.EOF` nor a `*http.MaxBytesError`. After the store call fails:
```go
if body.err != nil {
    if svc.release.Image.DisconnectIsClientError {
        // 400 "Client disconnected during chunked upload."
    } else {
        // today's answer
    }
}
```

**Data claim** (R12), shared by upload and `web-download`:
```go
claimImageData(ctx, id, status)     // queued → status, reserved_by = node, reserved_owner = owner id
finishImageData(ctx, id, from, ...) // from → active, size/checksum/format, claim cleared;
                                    //   CAS on status and owner
abandonImageData(id, from)          // delete stored data, then from → queued, claim cleared, CAS
                                    //   (no row once the sweep set killed); detached; the
                                    //   delete under the store's deadline, the reset 1 s
```
`activateUploadedImage` becomes `finishImageData`; upload's deferred rollback becomes
`abandonImageData(id, "saving")`.

**Sweep** (R12), `SweepInterruptedWrites(ctx)`: one statement, `UPDATE images SET status = 'killed',
reserved_by = NULL, reserved_owner = NULL WHERE status IN ('saving','importing') AND reserved_by =
$node AND reserved_owner IS NOT NULL AND reserved_owner <> $self AND reserved_owner NOT IN (SELECT
owner_id FROM reservation_owners WHERE last_heartbeat > $cutoff)`. The data stays for the image's
delete to reclaim. main passes it with Cinder's to `owner.Sweep` at startup and to
`owner.RunSweeps`.

**web-download** (R9, R10): `ImportImage` decodes `method.name` and `method.uri`; for `web-download`
it calls `svc.importFromWeb(c, imageID, uri)`:
1. lookup, then `queued` and format checks, in upstream's order;
2. `svc.importFilter.check(ctx, uri)`;
3. `claimImageData(ctx, id, "importing")`;
4. `http.NewResponseController(c.Writer).SetWriteDeadline(time.Time{})`;
5. `resp := client.Do(GET uri)` (non-2xx is a failure);
6. `storeImageData(ctx, id, "importing", http.MaxBytesReader(nil, resp.Body, svc.uploadCap))`; `net/http`
   enforces `Content-Length`, so no length check of our own;
7. `finishImageData(ctx, id, "importing", …)`.

On any failure after the claim, `abandonImageData(id, "importing")`. Answer `202`.

The import client is built once in `NewService`: `http.Client{Transport: &http.Transport{Proxy: nil,
DisableCompression: true, DisableKeepAlives: true, DialContext: filter.dial, TLSHandshakeTimeout: 1s, ResponseHeaderTimeout:
1s}, CheckRedirect: filter.checkRedirect}`. `filter.dial` resolves the host (1 s), drops refused
addresses (loopback, link-local, unspecified), and dials the first allowed one with a 1 s
`net.Dialer`.

**Store detail properties** (R6): a `map[string]func() gin.H` keyed by store type, so a new backend
adds one entry.

## Complexity Tracking

No violations to justify. Register entries 6, 7 and 8 (constitution v2.1.0) record the three divergences.

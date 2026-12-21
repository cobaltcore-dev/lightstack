---

description: "Task list for SPEC-038: Image — API of the actual and previous OpenStack release"
---

# Tasks: Image — API of the actual and previous OpenStack release

**Input**: `docs/specs/038-image-release-api/` — plan.md, spec.md, research.md (R1–R14), data-model.md,
contracts/image-api.md, quickstart.md
**Prerequisites**: SPEC-036 (`api_version`, `internal/apiversion`) in the branch base (`9903b93`);
constitution v2.1.0 (security ground in the necessity limit; register entries 6, 7 and 8 — FR-021,
FR-022, FR-020) already applied.

**Tests**: mandatory. Constitution test-first (NON-NEGOTIABLE) and FR-018. Every phase with tests
runs: RED tests → confirm they fail for the right reason → **approval gate** (the user reviews the
test strategy, constitution workflow step 2) → implementation → green.

**Test commands** (used throughout):
- PostgreSQL: `make db-up`, then
  `LIGHTSTACK_TEST_DB_URL='postgres://lightstack:secret@localhost:5432/lightstack?sslmode=disable' \`
  `go test -p 1 ./internal/... ./pkg/storage/...`
- SQLite: `LIGHTSTACK_TEST_DB_URL='sqlite:///tmp/ls-test/t.db' go test -p 1 ./internal/... ./pkg/storage/...`
- Per-release unit tests iterate `apiversiontest.Entries(t)` (both entries plus the synthetic one) or
  build `testRelease` (`internal/glance/release_test.go`, `actual`) and
  `apiversion.Select(apiversion.Previous)`.
- Contract tests read expectations from `apiversion.Select(os.Getenv("LIGHTSTACK_API_VERSION"))`, as
  `test/contract/version_table_test.go:21` does; run them once per value against a server started with
  that value.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: parallelizable (different file, no dependency on an incomplete task)
- **[Story]**: US1–US7 from spec.md

---

## Phase 1: Setup

**Purpose**: a known baseline and a test router that answers `405` as production does.

- [X] T001 Run both test commands and `go vet ./...` on the untouched branch; write every failure that
  predates this feature to `/tmp/issue-678/baseline.txt`, so later phases are judged against it
  (seeded-project tests are flaky without `-p 1`)
- [X] T002 In `internal/glance/images_db_test.go` `newGlanceTestRouterForService` (line 62): set
  `r.HandleMethodNotAllowed = true` and `r.NoMethod(middleware.MethodNotAllowedHandler())`, as
  `cmd/lightstack/main.go:937–938` does (`gin.New()` leaves it off and answers `404`). Add
  `newGlanceTestServiceFor(t, rel apiversion.Release, mode string) *Service` beside
  `newGlanceTestService` (line 53), which then calls it with `testRelease, "stub"`. Run the package's
  tests: still green

---

## Phase 2: Foundational (blocking for every story)

**Purpose**: the Image entry (R1); the store ids and ordered download (R6, R7); the service role; one
reservation-owner registry for the process and the image data claim with its sweep (R12, FR-020).

**⚠️ CRITICAL**: no story can start until this phase is complete.

### Tests (RED first)

- [X] T003 [P] RED: in `internal/apiversion/apiversion_test.go`, add `TestImageEntries`:
  - `Select(Previous).Image.Versions` equals the 18 Gazpacho `(id, status)` pairs of
    contracts/image-api.md in order; `Select(Actual).Image.Versions` the 19 Hibiscus pairs;
  - `actual` has `CacheMaintenance`, `StorePreference` and `DisconnectIsClientError` true, `previous`
    all false;
  - every entry has exactly one `CURRENT`, no duplicate id, and `Current()` returns it.

  Change the existing references to `r.Image` (lines 29, 98–102, 169–170, 196) to
  `r.Image.Versions`, and the clone test (line 196) to mutate `r.Image.Versions[0]`.
- [X] T004 [P] RED: create `pkg/storage/image_store_order_test.go`, building stores through the
  unexported seam `newImageStoreWith(mode string, downloads map[string]downloadFunc)` (no S3
  settings, no `/var/lib/lightstack`):
  - `Stores()` per mode: `stub` → `[local]`, `local` → `[local]`, `s3` → `[s3]`,
    `local,s3` → `[local s3]`, `local,rbd` → `[local rbd]`;
  - `DownloadImageFrom` with order `nil`, `[a]` and `[a a]` returns `a`'s bytes;
  - order `[b a]` tries `b` first and falls back to `a` when `b` fails before writing, and does
    **not** fall back when `b` fails after writing one byte (the error stands, nothing from `a` is
    appended);
  - `DownloadImage(ctx, id, w)` equals `DownloadImageFrom(ctx, id, w, nil)`.
- [X] T005 [P] RED: create `internal/reservation/owner_test.go` (database). The owner's own behaviour
  is tested here; Cinder's sweep tests, `TestHeartbeatRestoresADeletedRegistration` among them (it
  checks that a Cinder create is protected again), stay in `cinder` and are adapted by T016. Cases:
  - `Register` inserts the row and is idempotent;
  - one `Beat` restores a deleted registration;
  - `StaleCutoff(now)` is `now − 60 s`;
  - `PruneStopped` removes this node's stale owners and keeps live ones, this process's own whatever
    its heartbeat, and other nodes';
  - `Sweep` runs every given sweep, then prunes;
  - `RunSweeps` calls `Sweep` once per tick and stops with its context;
  - `Stop` ends the heartbeat and deletes the row.
- [X] T006 [P] RED: create `internal/glance/sweep_db_test.go` (database, stub store, a second owner
  registered through `internal/reservation` and aged past the stale window):
  - an image in `saving` and one in `importing`, both claimed by the stopped owner on this node, become
    `killed` after `SweepInterruptedWrites`: claim cleared, data still stored (`ImageExists` true);
  - `PUT …/file` on a `killed` image answers `409` (the `web-download` case is in T042); `DELETE`
    answers `204` and `ImageExists` turns false;
  - untouched: an image claimed by a live owner on this node, one claimed by this process, one claimed
    on another node, a `queued` and an `active` image;
  - `finishImageData` after the sweep matches no row and returns an error; `abandonImageData` after
    the sweep leaves the image `killed`;
  - `claimImageData` writes `reserved_by` = node and `reserved_owner` = owner id; `finishImageData`
    and `abandonImageData` clear both;
  - `abandonImageData` deletes the stored data, then resets to `queued`.
- [X] T007 **Gate**: run T003–T006; confirm they fail on the missing type, package, columns and
  functions (compile errors count). Present the test strategy of Phase 2 to the user and wait for
  approval

### Implementation

- [X] T008 In `internal/apiversion/apiversion.go`: add `type Image struct { Versions []Version;
  CacheMaintenance, StorePreference, DisconnectIsClientError bool }` with field comments naming the
  Hibiscus behaviour each gates, and `func (i Image) Current() Version`. `Release.Image` becomes
  `Image`; `clone()` clones `r.Image.Versions`
- [X] T009 In `internal/apiversion/table.go`: replace `var image` with `imageCache` (`v2.16`–`v2.14`),
  `imageMultiStore` (`v2.13`–`v2.8`) and `imageBase` (`v2.7`–`v2.0`), all `SUPPORTED`, each written
  once. `previous.Image = Image{Versions: slices.Concat(imageCache, imageMultiStore,
  []Version{{ID: "v2.17", Status: "CURRENT"}}, imageBase)}`. `actual.Image = Image{Versions:
  slices.Concat([]Version{{ID: "v2.18", Status: "CURRENT"}, {ID: "v2.17", Status: "SUPPORTED"}},
  imageCache, imageMultiStore, imageBase), CacheMaintenance: true, StorePreference: true,
  DisconnectIsClientError: true}`. Update the file's header comment (it says both entries share every
  value)
- [X] T010 Types only, in `internal/apiversion/apiversiontest/`: `synthetic.go` builds
  `Image: apiversion.Image{Versions: {v2.30 SUPPORTED, v2.31 CURRENT}}` (CURRENT **not** first, and
  neither id one a real entry lists first or as CURRENT, so the synthetic-differs test holds);
  `documents.go` `ImageVersions(img apiversion.Image)` lists `img.Versions`, and
  `ImageV2(img apiversion.Image)` still renders `img.Versions[0]` (US1 changes it to `Current()`, so
  US1's RED is red and nothing else is). Update the callers:
  `internal/glance/version_documents_test.go:22,24` and `test/contract/version_table_test.go:59–60`
  pass `rel.Image`
- [X] T011 Compile fix only, in `internal/glance/images.go`: `GetVersions` (line 177) iterates
  `svc.release.Image.Versions`; `GetVersionV2` (line 194) reads `svc.release.Image.Versions[0]`
- [X] T012 In `pkg/storage/image_store.go`: add `type downloadFunc func(ctx, imageID string, w
  io.Writer) error`, the unexported field `downloads map[string]downloadFunc` built by
  `NewImageStore` (`local` → `downloadImageLocal`, or the stub in stub mode; `s3` →
  `downloadImageS3`; `rbd` → `downloadImageRBD`), and the seam `newImageStoreWith` for tests. Add
  `Stores() []string` (R6) and `DownloadImageFrom(ctx, imageID string, w io.Writer, order []string)
  error`: it walks `order` (nil = `Stores()`) through a counting writer, returns on the first
  success, falls back only while nothing has been written, and otherwise returns the error.
  `DownloadImage` (line 637) becomes `return s.DownloadImageFrom(ctx, imageID, w, nil)`, and the mode
  `switch` goes
- [X] T013 [P] In `internal/common/roles.go`: add `const RoleService = "service"` with a comment
  (upstream's service persona, used by `stores_info_detail`)
- [X] T014 `make migration-fragment TICKET=678 NAME=image-data-claim`; fill the pair:
  - PostgreSQL up: `ALTER TABLE images ADD COLUMN reserved_by text, ADD COLUMN reserved_owner text;`;
    down drops both;
  - SQLite up: two `ALTER TABLE images ADD COLUMN … TEXT;`; down two `ALTER TABLE images DROP COLUMN
    …;`.

  Run `go test -p 1 ./internal/database/...` with each `LIGHTSTACK_TEST_DB_URL`
  (`TestMigrationsRoundTrip`, `TestSchemaParity`; the table count stays 78).
- [X] T015 Create `internal/reservation/owner.go`, moving `internal/cinder/reservation_owner.go`'s
  behaviour unchanged:
  - `type Owner struct { ID, Node string; pool database.DB; stop, done chan struct{} }` and
    `NewOwner(pool, node)` (`uuid.NewString()` id);
  - `Register`, `Heartbeat(ctx)` (the loop, re-registering a deleted row), `Stop`,
    `StaleCutoff(now)`;
  - `PruneStopped(ctx)`: the `DELETE FROM reservation_owners …` now at the end of Cinder's sweep;
  - `Sweep(ctx, sweeps ...func(context.Context))`: one pass — each sweep, then `PruneStopped`;
  - `RunSweeps(ctx, sweeps...)`: `Sweep` every stale window until the context ends;
  - the interval constants and their comments.
- [X] T016 Move Cinder onto the owner:
  - `internal/cinder/volumes.go` `NewService(pool, release, mode, cephPool, cephConf string, owner
    *reservation.Owner)` replaces the `nodeName` parameter and the `ownerID`/`hbStop`/`hbDone`
    fields; the reservation insert (line 580) writes `owner.Node`, `owner.ID`;
  - `internal/cinder/sweep.go` reads `owner.Node`, `owner.ID` and `owner.StaleCutoff(now)` and loses
    its prune (now in `RunSweeps`);
  - delete `internal/cinder/reservation_owner.go`;
  - update the 18 `NewService` call sites in `internal/cinder/*_test.go` to
    `reservation.NewOwner(testPool, "<node>")`, and the owner calls in `sweep_db_test.go` to the
    owner's methods.

  Cinder's tests green.
- [X] T017 In `internal/glance/images.go`:
  - `NewService` gains a last parameter `owner *reservation.Owner`; update the 7 test call sites
    (`grep -rn 'NewService(' internal/glance`);
  - add `claimImageData(ctx, id, status string) (bool, error)`: `queued → status`, writing
    `reserved_by` and `reserved_owner`;
  - `activateUploadedImage` becomes `finishImageData(ctx, id, from string, size, normalized,
    checksum)`: `→ active`, claim cleared, `WHERE status = from AND reserved_owner = owner.ID`;
  - add `abandonImageData(id, from string)`: `imageStore.DeleteImage` first, then `from → queued` with
    the claim cleared, compare-and-set on status and owner (no row when the sweep has set `killed`),
    detached from the request: the delete under the store's own deadline, the reset under 1 s;
  - `UploadImageData` uses the three, replacing its inline claim (line 1098) and deferred rollback
    (line 1110).
- [X] T018 Create `internal/glance/sweep.go` with `func (svc *Service) SweepInterruptedWrites(ctx
  context.Context)`: the one `UPDATE … SET status = 'killed'` of plan Design notes, keyed by node,
  not-self owner and stale liveness; it touches no stored data; log the count as Cinder's sweep
  does
- [X] T019 In `cmd/lightstack/main.go` (lines 300–315, 504, 520):
  - build one `reservation.NewOwner(pool, nodeName)` before Cinder; `Register` (fatal on error);
    `go owner.Heartbeat(ctx)`;
  - pass the owner to `cinder.NewService` and `glance.NewService`;
  - after both services exist, before the listeners open, call
    `owner.Sweep(ctx, cinderService.SweepInterruptedReservations, glanceService.SweepInterruptedWrites)`;
    then `go owner.RunSweeps(sweepCtx, the same two)`;
  - on shutdown, stop the sweeper, then `owner.Stop()`.
- [X] T020 Run both test commands: T003–T006 green; nothing else newly red against T001's baseline

---

## Phase 3: User Story 1 — A client discovers the right Image version for the release (P1) 🎯 MVP

**Goal**: `GET /` lists upstream's 18 or 19 entries, `GET /v2` names the CURRENT one.

**Independent test**: quickstart §3 under both values.

### Tests for User Story 1 (RED first)

- [X] T021 [P] [US1] RED:
  - in `internal/apiversion/apiversiontest/documents.go`, `ImageV2` renders `img.Current()`;
  - in `internal/glance/version_documents_test.go`, add explicit assertions: `previous` lists 18
    entries with `v2.17` `CURRENT` at index 9; `actual` lists 19 with `v2.18` `CURRENT` at index 0;
    `GET /v2` names `v2.17` and `v2.18` respectively. Fix the doc comment (line 12: "/v2 shows the
    first").

  `TestImageVersionDocuments` and `test/contract/version_table_test.go` now fail for `previous` and
  the synthetic entry.
- [X] T022 [US1] **Gate**: confirm T021 fails only for `previous` and the synthetic entry (`GET /v2`
  shows their first entry, `v2.16` and `v2.30`, instead of the CURRENT one). Approval

### Implementation for User Story 1

- [X] T023 [US1] In `internal/glance/images.go` `GetVersionV2`: `v := svc.release.Image.Current()`; fix
  its doc comment
- [X] T024 [US1] Run the package and `test/contract/version_table_test.go` (both values): green

---

## Phase 4: User Story 5 — Image functions live at upstream's paths (P2)

**Ordered before US2**: the `previous` answer to the cache `POST`s (`405`, `Allow` = DELETE, PUT) comes
from the `PUT`/`DELETE /cache/:id` routes this story registers (FR-007).

**Goal**: cache, store and import-method discovery at upstream's paths with upstream's bodies; the old
paths answer as upstream; `POST …/stage` refused.

**Independent test**: quickstart §4 under both values; the OpenStack CLI's cache commands work.

### Tests for User Story 5 (RED first)

- [X] T025 [P] [US5] RED: create `internal/glance/routes_test.go` (no database). It builds a stub
  service per entry of `apiversiontest.Entries` with T002's router and asserts only answers the router
  gives before any handler runs. For each row of research R3's old-path table, the status and, for
  `405`, the `Allow` header as a **set**:
  - `GET /cache/images` → 405 {DELETE, PUT};
  - `PUT`/`DELETE /cache/images/<uuid>`, `GET /stores`, `GET /stores/info` → 404;
  - `GET /images/<uuid>/import` → 405 {POST};
  - `POST /images/<uuid>/stage` → 405 {PUT}.

  The new routes are checked through `r.Routes()` (method and path present): `GET /info/import`,
  `GET /info/stores`, `GET /info/stores/detail`, `GET /cache`, `DELETE /cache`, `PUT /cache/:id`,
  `DELETE /cache/:id`.
- [X] T026 [P] [US5] RED: create `internal/glance/cache_api_test.go` (database, `requireDB`), cases
  from contracts/image-api.md "Cache (both)":
  - `GET /cache`: admin `200`, `cached_images[]` with `image_id`, `hits` `0`, `last_accessed` and
    `last_modified` JSON **numbers** equal to `cached_at` in epoch seconds, `size`; `queued_images` `[]`;
    member `403`;
  - `DELETE /cache`: member `403`; admin with no header or `cache` → `204` and nothing cached; with
    `QUEUE` → `204` and the cache unchanged; with `bogus` → `400` with upstream's message, unchanged;
  - `PUT /cache/{id}`: unknown id `404`; another project's private image as member `404` (before `403`);
    a visible image as member `403`; a `queued` image as admin `400` "Only images with status active can
    be targeted for queueing"; an active one `202`, then listed;
  - `DELETE /cache/{id}`: neither image nor cached `404`; member `403`; admin `204`, no longer listed;
    `DELETE /cache/images` → `404`.

  Move `TestImageCacheManagementAdminOnly_DB` (`internal/glance/upload_authz_test.go:71`) here,
  rewritten to the new paths.
- [X] T027 [P] [US5] RED: create `internal/glance/stores_test.go` (no database; a real service per mode:
  every mode builds without S3 settings, so no seam is needed):
  - for each mode of research R6, `GET /info/stores` lists `Stores()` with `default: "true"` (a
    string) on the first only, plus today's descriptions;
  - `GET /info/stores/detail` as admin and as `service` → `200` with `type` (`file`/`s3`/`rbd`), the
    per-type `properties` keys of research R6 and `weight` 0; as member `403`;
  - `GET /info/import` → the `import-methods` object, value `["glance-direct", "web-download"]`.
- [X] T028 [P] [US5] RED, contract (`test/contract/glance/`):
  - `cache_test.go`: every URL to `client.ServiceURL("cache")` / `("cache", id)`; the clear test sends
    no body and expects `204`; the list test decodes the times as numbers;
  - `import_test.go`: staging through `imagedata.Stage` (`PUT`), import methods through
    `imageimport.Get`;
  - `tasks_test.go:161`: stores at `ServiceURL("info", "stores")`;
  - new `release_paths_test.go`: the old paths' answers of T025, against the server.
- [X] T029 [US5] **Gate**: confirm T025–T028 fail because the routes and bodies are today's. Approval

### Implementation for User Story 5

- [X] T030 [US5] `internal/glance/images.go` `RegisterRoutes` (lines 83–160):
  - remove `POST /images/:id/stage`, `GET /images/:id/import`, `GET /stores`, `GET /stores/info` and
    the four `/cache/images…` routes;
  - register `GET /info/import`, `GET /info/stores`, `GET /info/stores/detail`, `GET /cache`,
    `DELETE /cache`, `PUT /cache/:id`, `DELETE /cache/:id` (plan Design notes);
  - update the grouping comments.
- [X] T031 [US5] Rewrite `internal/glance/cache.go` to research R5:
  - `ListCache` builds upstream's body, times as `float64(t.UnixNano())/1e9` of `cached_at`;
  - `ClearCache` reads `x-image-cache-clear-target` (lower-cased; `''`/`cache` clear, `queue` no-op,
    else `400`) and answers `204`;
  - `CacheImage`: visibility lookup with `common.ImageVisibleSQL` → `common.RequireAdmin` → `active`
    → `UPDATE … SET cached_at = now()` → `202`;
  - `DeleteCacheEntry`: visible-or-cached lookup → admin → `UPDATE … SET cached_at = NULL` → `204`.

  Remove `ListCachedImages`, `PrefetchImage` and `DeleteCachedImage`. Messages per
  contracts/image-api.md.
- [X] T032 [P] [US5] store discovery, moved out of `internal/glance/tasks.go` into a new
  `internal/glance/stores.go` (one `storeKinds` table per kind: type, description, properties):
  - `ListStores` builds from `svc.imageStore.Stores()` (first = `default: "true"`, descriptions kept);
  - `GetStoresInfo` becomes `GetStoresDetail`: admin or `common.RoleService`, else
    `common.NewForbiddenError`; `type`, `properties` and `weight` 0 from a `map[string]func() gin.H`
    keyed by store type;
  - `s3_store_large_object_chunk_size` read from `pkg/storage`'s part size through an exported
    accessor, not a copied number.
- [X] T033 [P] [US5] `internal/glance/import.go` `GetImageImportInfo`: no image parameter, no lookup;
  answers the `import-methods` object (line 151 body unchanged)
- [X] T034 [US5] Run both test commands and the Glance contract tests for both values: green

---

## Phase 5: User Story 2 — An operator maintains the image cache through the API (P1)

**Goal**: under `actual`, clean, prune and nodes; under `previous`, upstream's `405`/`404`.

**Independent test**: quickstart §5 under both values, as admin and as member.

### Tests for User Story 2 (RED first)

- [X] T035 [P] [US2] RED: extend `internal/glance/cache_api_test.go`, both entries:
  - **`actual`, `POST /cache/clean`**: an active and a `deactivated` cached image; admin gets `200`
    with an empty body, only the active one stays cached; member `403`, nothing changes.
  - **`actual`, `POST /cache/prune`**: three cached active images with `size_bytes` 6, 4 and 3 GiB, in
    `cached_at` order. Admin gets `200` `{"total_files_pruned":1,"total_bytes_pruned":6442450944}`;
    the two newest stay. A second prune → `0`/`0`. Member `403`.
  - **`actual`, `GET /cache/nodes/{id}`**: admin `409` "Centralized caching is not enabled" for an
    existing and an unknown id; member `403`. `PUT /cache/clean`, `GET /cache/prune` → `405` {POST};
    `POST /cache/nodes/<id>` → `405` {GET}.
  - **`previous`**: `POST /cache/clean` and `/cache/prune` → `405` {DELETE, PUT}, nothing changes;
    `GET /cache/nodes/<id>` → `404`.
  - **Serialization (PostgreSQL)**: two prunes started together over 6+4+3 GiB report 1 file pruned
    in total.
- [X] T036 [P] [US2] RED, contract: create `test/contract/glance/cache_maintenance_test.go`. Per the
  selected entry's `Image.CacheMaintenance`, either: admin clean `200`, prune `200` with both keys,
  nodes `409`; or `405`, `405`, `404`. The member refusals are T035's (a contract test would need a
  second user)
- [X] T037 [US2] **Gate**: confirm T035–T036 fail (routes absent under `actual`). Approval

### Implementation for User Story 2

- [X] T038 [US2] `internal/glance/cache.go`: `CleanCache`, `PruneCache` (constant
  `cacheMaxBytes int64 = 10 << 30` with a comment naming upstream's `image_cache_max_size` default),
  `CachedNodes`, each admin-gated first. Clean, prune and clear run in `database.WithTx` after
  `database.AdvisoryLock(ctx, tx, "glance-cache")`. Prune's SQL is plan Design notes steps 1–3
  (`= ANY($1)` with `[]string`)
- [X] T039 [US2] `internal/glance/images.go` `RegisterRoutes`: under
  `if svc.release.Image.CacheMaintenance`, register the three routes and, via a new helper
  `rejectOtherMethods(r gin.IRoutes, path, allowed string)`, the `405` handlers of research R3. The
  helper sets `Allow` and sends `common.NewMethodNotAllowedError(c.Request.Method)`
- [X] T040 [US2] Run both test commands and the contract test for both values: green

---

## Phase 6: User Story 6 — A web-download import brings the image in, safely (P1)

**Goal**: `web-download` fetches and stores the image under upstream's rules, answering after the
fetch (FR-021), for both values; `import_from` held to the same rules.

**Independent test**: quickstart §6; the unit suite's `httptest` cases.

### Tests for User Story 6 (RED first)

- [X] T041 [P] [US6] RED: create `internal/glance/web_download_filter_test.go`, a table over
  `importFilter.check(ctx, uri)` with a stub resolver injected through the filter (no real DNS):
  - **refused**:
    - `ftp://`, `file:///etc/passwd`, `http://h:8080/`;
    - `http://2130706433/`, `http://0x7f000001/`, `http://017700000001/`, `http://127.1/`;
    - `http://127.0.0.1/`, `http://[::1]/`, `http://[::ffff:127.0.0.1]/`, `http://169.254.169.254/`,
      `http://[fe80::1]/`;
    - `http://0.0.0.0/`, `http://[::]/`, `http://[::ffff:0.0.0.0]/` (FR-022);
    - a name resolving only to `127.0.0.1`, a name resolving only to `0.0.0.0`, and a name that does
      not resolve.
  - **allowed**: `http://10.0.0.5/`, `https://192.168.1.1:443/`; a name resolving to a public and a
    loopback address (`dial` drops the loopback one, asserted separately); `127.0.0.1` when listed in
    `importAllowedHosts`.
- [X] T042 [P] [US6] RED: create `internal/glance/web_download_test.go` (database; `httptest` servers;
  `svc.importAllowedHosts` set to the server's host; `svc.uploadCap` lowered as
  `TestOverCapUploadAnswers413` does), both entries:
  - **Success**: a queued raw/bare image imported from a 3-byte source → `202`; on that answer the
    image is already `active` with size 3 and the source's MD5; `ImageExists` true.
  - **No transfer decoding**: a source that answers with `Content-Encoding: gzip` whatever it is asked
    → the stored bytes and MD5 are the gzip bytes sent; the request carried no `Accept-Encoding: gzip`.
  - **Long fetch**: the engine served by an `httptest.NewUnstartedServer` with `WriteTimeout` 200 ms;
    the source sends its body over 600 ms → the client still receives `202`, and the image is `active`.
  - **Cap**: the source streams cap+1 bytes chunked, without `Content-Length` → the image is `queued`,
    `ImageExists` false.
  - **Short body**: the source declares `Content-Length: 10` and sends 3 (hijacked connection) →
    `queued`, no data.
  - **Redirects**: a redirect to `http://127.0.0.2/` (not allowed) → `queued`, the target never hit;
    a redirect to `http://2130706433/` and one to `http://0.0.0.0:80/` → the same.
  - **Non-2xx**: a `404` source → `queued`.
  - **Before any fetch**: no `uri` → `400`; a URI failing the filter → `400` "URI for web-download does
    not pass filtering: <uri>", still `queued`; an `active` image → `409`; a missing `container_format`,
    then `disk_format` → `409` with upstream's messages; another project's image → `404`.
  - **Claim**: during the fetch the image reads `importing` with this node and owner recorded; after a
    failure the claim is cleared.
  - **Killed image**: a `web-download` import on a `killed` image → `409`, nothing fetched.
  - **Other methods**: `glance-direct` still answers as today.
- [X] T043 [P] [US6] RED: create `internal/glance/tasks_import_from_test.go` (database): `type: import`
  with `import_from` missing, `""`, `file:///x`, `filesystem:///x`, `ftp://h/x`, `http://127.0.0.1/x`,
  `http://0.0.0.0/x` →
  `400`, each with its message from contracts/image-api.md, and no `image_tasks` row;
  `http://10.0.0.5/x` → `201`; `type: other` → unchanged
- [X] T044 [P] [US6] RED, contract: create `test/contract/glance/web_download_test.go`. Import with
  `http://127.0.0.1/x`, `http://2130706433/x` and `http://0.0.0.0/x` → `400`, and the image stays
  `queued`.
  `POST /v2/tasks` with `file:///etc/passwd` → `400`
- [X] T045 [US6] **Gate**: confirm T041–T044 fail (no filter; today's import activates without data).
  Approval

### Implementation for User Story 6

- [X] T046 [US6] Create `internal/glance/web_download.go`, the filter (research R10):
  - `type importFilter struct { allowedHosts []string; resolver interface{ LookupNetIP(ctx, network,
    host string) ([]netip.Addr, error) } }`;
  - `check(ctx, uri)` does scheme, port, host normalisation and the address step;
  - `allowedAddrs(ctx, host)` returns the addresses that pass: not loopback, link-local or
    unspecified (`IsUnspecified`, FR-022), after unwrapping IPv4-mapped addresses;
  - `dial(ctx, network, addr)` re-resolves, filters and dials the first allowed address with a 1 s
    `net.Dialer`;
  - `checkRedirect(req, via)` runs `check` on `req.URL`, with at most 10 hops.

  Resolution is bounded at 1 s.
- [X] T047 [US6] In `web_download.go`, the import client and the fetch (research R9):
  - `newImportClient(f importFilter) *http.Client`: `Proxy: nil`, `DisableCompression: true`,
    `DialContext: f.dial`, `TLSHandshakeTimeout` and `ResponseHeaderTimeout` 1 s,
    `CheckRedirect: f.checkRedirect`;
  - the cap is `http.MaxBytesReader(nil, body, svc.uploadCap)`, the reader upload already uses,
    rather than a reader of its own;
  - `(svc) importFromWeb(c, imageID, uri)`: steps 2–8 of research R9 — the checks,
    `claimImageData(…, "importing")`, `http.NewResponseController(c.Writer).SetWriteDeadline(time.Time{})`,
    the fetch into `storeImageData` (the store-and-finish step upload now shares: MD5 tee,
    `UploadImage`, `finishImageData`), or `abandonImageData(id, "importing")` on any failure.

  `Service` gains `importFilter` (a pointer: tests admit their local servers through its
  `allowedHosts` and `allowedPorts`, upstream's allowed_hosts and allowed_ports) and `importClient`,
  bound to that filter.
- [X] T048 [US6] `internal/glance/import.go` `ImportImage`: decode `method.name` and `method.uri`; for
  `web-download` call `svc.importFromWeb`; every other method keeps today's path unchanged
- [X] T049 [US6] `internal/glance/tasks.go` `CreateTask`: for `type == "import"`, validate
  `input.import_from` (research R11) before the insert, reusing `svc.importFilter.check`
- [X] T050 [US6] Run both test commands and the contract test for both values: green

---

## Phase 7: User Story 3 — A consumer prefers a store when downloading (P2)

**Goal**: `?prefer=` orders the stores under `actual`, ignored under `previous`.

**Independent test**: the unit cases below; quickstart §7 in real mode (`local,s3`).

### Tests for User Story 3 (RED first)

- [X] T051 [P] [US3] RED: create `internal/glance/download_prefer_test.go` (database, stub mode, an
  active image with uploaded bytes), both entries:
  - **`actual`**:
    - `prefer=local` → `200` and the bytes; `prefer= local ,` and `prefer=,` behave the same;
    - `prefer=s3` → `400` "Store 's3' is not configured.", no body bytes;
    - an invisible image with `prefer=s3` → `404`;
    - a `queued` visible image: `prefer=s3` → `400`, `prefer=local` → `409`.
  - **`previous`**: `prefer=s3` → `200` and the bytes; a `queued` image → `409`.
- [X] T052 [P] [US3] RED, contract: add to `test/contract/glance/release_paths_test.go`: download with
  `prefer=local` → `200`; with `prefer=nope` → `400` under `actual`, `200` under `previous`
- [X] T053 [US3] **Gate**: confirm T051–T052 fail (`prefer` ignored today). Approval

### Implementation for User Story 3

- [X] T054 [US3] `internal/glance/images.go` `DownloadImageData` (line 1185): add
  `svc.downloadOrder(c) ([]string, *common.OpenStackError)`. It returns nil unless
  `svc.release.Image.StorePreference`. Otherwise it splits, trims and de-duplicates the items, then
  appends the remaining `Stores()`; an unknown id is `400`. Call it between the visibility lookup and
  the `active` check, then `svc.imageStore.DownloadImageFrom(ctx, imageID, writer, order)`
- [X] T055 [US3] Run both test commands and the contract test for both values: green

---

## Phase 8: User Story 4 — An interrupted upload leaves a clean image behind (P2)

**Goal**: a body read error is a client disconnect: `400` under `actual`, today's answer under
`previous`, image `queued`, nothing stored. (A process that stops mid-upload is Phase 2's sweep.)

**Independent test**: the unit cases below; the contract test over raw TCP.

### Tests for User Story 4 (RED first)

- [X] T056 [P] [US4] RED: create `internal/glance/upload_disconnect_test.go` (database). The request
  body is a reader that yields 3 bytes, then `io.ErrUnexpectedEOF`, and a second variant ends with
  `syscall.ECONNRESET`. Run it with the stub store and with the local store, the latter with
  `paths.SetBase(t.TempDir())` before the store is built and the previous base restored in
  `t.Cleanup`. Cases, both entries:
  - `PUT /images/{id}/file`: `actual` `400` "Client disconnected during chunked upload.", `previous`
    `503`; the image is `queued` with its claim cleared, `ImageExists` false, no file left under the
    temp base; a complete retry → `204` and `active`;
  - `PUT /images/{id}/stage`: `actual` `400` with the same message, `previous` `400` "Failed to read
    image data"; the image is `queued`;
  - an over-cap body still answers `413` under both (no regression of `TestOverCapUploadAnswers413`).
- [X] T057 [P] [US4] RED, contract: create `test/contract/glance/upload_disconnect_test.go`. A raw TCP
  connection to the Image endpoint sends `PUT /v2/images/<id>/file` with the token,
  `Content-Type: application/octet-stream`, `Content-Length: 100`, 3 body bytes, and closes. Polling
  `GET /v2/images/<id>` reads `queued` within 2 s; a following `imagedata.Upload` succeeds
- [X] T058 [US4] **Gate**: confirm T056 fails only on the `actual` statuses and messages, and T057 on
  the server as built today if it leaves the image in `saving`. Approval

### Implementation for User Story 4

- [X] T059 [US4] Add `recordingReader` to `internal/glance/images.go`: it keeps the first read error
  that is neither `io.EOF` nor `*http.MaxBytesError`.
  - `UploadImageData`: wrap the body after the `MaxBytesReader`; on a store failure with a recorded
    error and `svc.release.Image.DisconnectIsClientError`, answer `400` "Client disconnected during
    chunked upload.".
  - `StageImageData` (`internal/glance/import.go`): wrap the body the same way; with the flag, a
    recorded error answers with that message instead of "Failed to read image data".
- [X] T060 [US4] Run both test commands and the contract test for both values: green

---

## Phase 9: User Story 7 — The evidence is on record (P3)

**Goal**: the spec's table holds after implementation; the docs state Image per release.

- [X] T061 [P] [US7] `docs/compatibility/OPENSTACK_COMPATIBILITY_REPORT.md` (Glance section, line 300,
  and the summary row, line 33): Image per value — the two version lists, the cache endpoints and their
  `previous` answers, `prefer`, the disconnect answer, the moved paths, `web-download` with its rules
  and its answer after the fetch (register entry 6), the refused unspecified addresses (register
  entry 7), images a stopped process left mid-write becoming `killed` (register entry 8), `POST …/stage`
  refused
- [X] T062 [P] [US7] `docs/UPGRADING.md`: one entry for this feature naming:
  - every moved path (old → new);
  - `POST …/stage` → use `PUT`;
  - cache times now numbers;
  - `web-download` now fetches, answers once the image is imported, and refuses loopback,
    link-local, unspecified (`0.0.0.0`, `::`) and encoded-IP sources;
  - the `import_from` refusals;
  - images left in `saving` or `importing` by a stopped process now become `killed` (delete and
    recreate them; deleting reclaims their data);
  - Block Storage and Image share one reservation owner per process.
- [X] T063 [P] [US7] `docs/blueprint.md`, `docs/testing/BLUEPRINT_TEST_COVERAGE.md`: replace the old
  paths (`grep -n 'cache/images\|v2/stores\|/import"\|stores/info'`)
- [X] T064 [US7] Re-read the spec's per-endpoint table against the implemented `RegisterRoutes` and
  the tests: every row's result holds; fix the table, not the code, where only wording differs; the
  closing count (61) still holds

---

## Phase 10: Polish & Cross-Cutting

- [X] T065 [P] `test/quick_test.sh` `test_glance` (line 155), under both values:
  - `GET /` lists a `CURRENT` entry equal to the selected value's (`v2.18` for `actual`, `v2.17` for
    `previous`, read from `LIGHTSTACK_API_VERSION`);
  - `GET /v2/info/import` lists `web-download`;
  - the cache calls `openstack cached image queue`, `list`, `delete` and `clear` make, with curl;
    the CLI itself is covered by the conformance suite: `test/cli/manifest/image.json` gains
    `image.cache.{queue,list,delete,clear}` and `test/cli/suites/image.sh` their cases (SC-007; 18/18
    with the pinned python-openstackclient 7.0.0 and with 10.4.0).
- [X] T066 FR-017 guard: `grep -rnE 'release\.Name|"(actual|previous)"' internal/glance` returns
  nothing; the per-release behaviour reads only `svc.release.Image`
- [X] T067 `make fmt`, `make lint` (on stale-path findings: `.tools/bin/golangci-lint cache clean`),
  `go vet ./...`
- [X] T068 Both test commands, full, `-p 1`: green against T001's baseline
- [X] T069 Contract suite (`test/contract/...`) against a server per value: green
- [X] T070 Quickstart §1–§6 and §9 by hand under both values; §6's internet import and §7 (`local,s3`)
  on a real-mode host (the host-testing runbook for this spec)
  - done 2026-12-17 on the dev host against a SQLite-backed server in `local` mode: §3–§6 and §9
    under both values (§4 with `openstack cached image …` from python-openstackclient 10.4.0; §6's
    internet import of cirros 0.6.2: `202` after 3 s, `active`; §9 found T074). §7 done through
    `HOST_TESTING.md` (Glance on `local,s3` against a `ceph/demo` RGW container): `prefer=s3` reads
    RGW first under `actual`, is ignored under `previous`. Running every runbook block found T075;
    the user's own run of the runbook, 2026-12-17, passed every step, after §2.5's and §1.1's URLs
    got a space before the next shell character (zsh `url-quote-magic` escaped it on paste)
- [X] T071 Append to `~/code/lightstack/epic-672-bug-gaps.md` the spec's Flamingo-era gaps
  (Assumptions) and research R2 (`300` and `/versions`), plus the `glance-download`/`copy-image`
  import methods that are accepted and do nothing
- [X] T072 `CLAUDE.md`: the 038 entry states the schema change (`images.reserved_by`,
  `reserved_owner`) and `internal/reservation`; the "Two database backends" paragraph names image
  data claims beside volume and snapshot reservations
- [X] T074 Found in T070 §9: deleting a `killed` image left the local store's `image-<id>.raw.upload`
  behind, so FR-020's "deleting it reclaims its data" did not hold in `local` mode. RED
  `TestDeleteImageLocalRemovesInterruptedWrites` (`pkg/storage/image_store_order_test.go`); GREEN:
  `deleteImageLocal` also removes the image's `.upload` and `.convert` temp files, their suffixes now
  named once (`uploadTempSuffix`, `convertTempSuffix`) for the writer and the delete. §9 re-run: no
  file left
- [X] T075 Found running `HOST_TESTING.md` §2.8 on `local,s3`: `TestGlanceUploadDisconnect_Contract`
  polled for `queued` right after closing its raw connection, before the server had claimed the image,
  so the following upload could meet the claim (409); the undo's RGW delete made the window wide.
  The test now waits for `saving` before it closes, then for `queued` (`waitForStatus`)
- [X] T073 Tick the done items in the issue's `## Checklist` comment (cloud-storage#678, comment
  7796460971), keeping existing ticks

### Branch review fixes (2026-12-17-review.md)

- [X] T076 SRC-1, FR-023: `POST …/import` checked in upstream's order (`importRequest.method`,
  `importRefusal`, `importImageRefusal` in `internal/glance/import.go`): body `400`s before the lookup,
  then `active`, the method's status, the formats; `glance-direct` activates compare-and-set on
  `uploading` (`importStaged`). RED first: `TestImportChecks`, `TestGlanceImportChecks_Contract`
- [X] T077 SRC-2, FR-021: the `web-download` fetch runs under `context.WithoutCancel`, so a client
  that stops waiting does not cancel it (`TestWebDownloadOutlastsTheClient`, RED first)
- [X] T078 SRC-3: tests for the dial pin, the redirect limit, the lost claim, `downloadOrder` on
  `local,s3`, the finalise after the sweep, `DownloadImageFrom`'s repeated and unconfigured stores
- [X] T079 SRC-5: `NewImageStore` refuses a storage mode naming an unknown store
  (`TestNewImageStoreRejectsUnknownStores`, RED first)
- [X] T080 SRC-6–SRC-10: `newImageStoreWith` moved to its test; `uploadRefusal`, `uploadFailure`,
  `cacheTargetOf`, `listCached`, `scanCachedImage`, `oldestOverCap` extracted;
  `storage.ImageStoreOptions`; `deleteImageLocal`'s comment; `reservation.StaleCutoff`
- [X] T081 SRC-4 (no code change: the store bounds its delete), MD-1–MD-4: research R9, plan, the
  constitution's sync report, `UPGRADING.md`, the coverage doc
- [X] T082 `TestGlanceStoresDetail_Contract` and the contract suite under both values (green), and
  `test/quick_test.sh` under both values (23/23)

---

## Dependencies & Execution Order

### Phase dependencies

- **Setup (T001–T002)**: none.
- **Foundational (T003–T020)**: after Setup; gate T007 precedes T008–T019. T016 needs T015; T017 needs
  T014 and T015; T018 needs T017; T019 needs T016–T018.
- **US1 (T021–T024)**: after Foundational.
- **US5 (T025–T034)**: after Foundational.
- **US2 (T035–T040)**: after US5. T030 gives `previous` its `405` through `PUT`/`DELETE /cache/:id`, and
  T031 holds the lock and handlers US2 extends.
- **US6 (T041–T050)**: after Foundational (T017's claim helpers). Independent of US1, US5 and US2,
  except that T048 and T049 edit files US5 also edits (`import.go`, `tasks.go`): run them after T032
  and T033.
- **US3 (T051–T055)**: after Foundational (T012).
- **US4 (T056–T060)**: after Foundational (T017). T059 edits `UploadImageData`, as T017 does.
- **US7 (T061–T064)**: after US1–US6.
- **Polish (T065–T073)**: after everything.

### Within each story

RED test tasks → confirm they fail for the right reason → approval gate → implementation → green. The
contract tests go RED against a server built before the implementation.

### Story order

```text
Setup ─ Foundational ─┬─ US1 (P1, MVP) ─────────────┐
                      ├─ US5 (P2) ─ US2 (P1) ────────┤
                      ├─ US6 (P1) ───────────────────┼─ US7 ─ Polish
                      ├─ US3 (P2) ───────────────────┤
                      └─ US4 (P2) ───────────────────┘
```

US2 is P1 but follows US5, which carries the routes it stands on.

## Parallel Opportunities

- T003–T006 (different packages); T013 alongside T008–T012.
- RED tests within a story: T025–T028; T035–T036; T041–T044; T051–T052; T056–T057.
- After Foundational, separate agents can take US1, US5→US2, US6, US3 and US4. Shared files need care:
  - `images.go`: T023, T030, T039, T054 and T059 edit it, in different functions; serialize those
    edits;
  - `import.go`: T033, T048, T059;
  - `tasks.go`: T032, T049.
- T061–T063.

### Example: Foundational RED in parallel

```text
Task: "T003 Image entries in internal/apiversion/apiversion_test.go"
Task: "T004 store order in pkg/storage/image_store_order_test.go"
Task: "T005 owner registry in internal/reservation/owner_test.go"
Task: "T006 interrupted-write sweep in internal/glance/sweep_db_test.go"
```

### Example: US6 RED in parallel

```text
Task: "T041 [US6] filter table in internal/glance/web_download_filter_test.go"
Task: "T042 [US6] fetch cases in internal/glance/web_download_test.go"
Task: "T043 [US6] import_from in internal/glance/tasks_import_from_test.go"
Task: "T044 [US6] refusals in test/contract/glance/web_download_test.go"
```

## Implementation Strategy

### MVP (US1)

1. Setup (T001–T002), Foundational (T003–T020).
2. US1 (T021–T024). Stop: quickstart §3 under both values. Every client now negotiates against the
   right list.

### Incremental

1. US5 then US2: the cache API usable by the CLI, then maintenance under `actual`.
2. US6: the security-relevant change, both values.
3. US3 and US4: the remaining Hibiscus behaviours.
4. US7 docs, Polish.

### Counts

| Phase | Tasks |
|---|---|
| Setup | 2 (T001–T002) |
| Foundational | 18 (T003–T020, gate T007) |
| US1 | 4 (T021–T024, gate T022) |
| US5 | 10 (T025–T034, gate T029) |
| US2 | 6 (T035–T040, gate T037) |
| US6 | 10 (T041–T050, gate T045) |
| US3 | 5 (T051–T055, gate T053) |
| US4 | 5 (T056–T060, gate T058) |
| US7 | 4 (T061–T064) |
| Polish | 11 (T065–T075) |
| Branch review fixes | 7 (T076–T082) |
| **Total** | **82** |

# Research: Image — API of the actual and previous OpenStack release

Every decision below was checked against the code on this branch (base `9903b93`) and against Glance
`stable/2026.1` `6bf3a04` and `stable/2026.2` `ed8e197`.

## R1 — The Image entry of the version table

**Decision**: `Release.Image` becomes a struct:

```go
type Image struct {
    Versions []Version // upstream's order; exactly one CURRENT
    CacheMaintenance        bool // POST /v2/cache/clean, POST /v2/cache/prune, GET /v2/cache/nodes/{id} (Hibiscus)
    StorePreference         bool // ?prefer= on GET /v2/images/{id}/file (Hibiscus)
    DisconnectIsClientError bool // an upload cut short by the client is a 400 (Hibiscus)
}
func (i Image) Current() Version // the CURRENT entry
```

`table.go` writes each shared run of versions once and composes the two lists with `slices.Concat`:

| Variable | Entries |
|---|---|
| `imageCache` | `v2.16`, `v2.15`, `v2.14` SUPPORTED |
| `imageMultiStore` | `v2.13` … `v2.8` SUPPORTED |
| `imageBase` | `v2.7` … `v2.0` SUPPORTED |

- `previous.Image.Versions = imageCache + imageMultiStore + {v2.17 CURRENT} + imageBase` (18).
- `actual.Image.Versions = {v2.18 CURRENT, v2.17 SUPPORTED} + imageCache + imageMultiStore + imageBase` (19).
- `actual` sets the three flags; `previous` none. `clone()` clones `Image.Versions`.

**Rationale**: the Identity precedent (SPEC-037 R5): one flag per behaviour that differs, set on the
entry, read by the service. `Current()` replaces the "CURRENT one first" rule, which Gazpacho's own
order breaks (`versions.py` appends `v2.17` after the multi-store block for both cache settings).

**Alternatives**: one `Hibiscus bool` (rejected: names a release, not a behaviour, and the next swap
would need to split it); keeping `[]Version` and reordering so CURRENT is first (rejected: not
upstream's document, FR-001).

## R2 — Version documents

**Decision**: `GetVersions` renders `Image.Versions` in order, as today. `GetVersionV2` renders
`Image.Current()`. The test helpers `apiversiontest.ImageVersions` and `ImageV2` follow, and a table
test holds every entry to exactly one CURRENT Image version and no duplicate id.

**Out of scope, recorded for the bug ticket**: upstream answers `GET /` with `300 Multiple Choices`
and serves `GET /versions` (`200`); Lightstack answers `200` at `/` and does not route `/versions`. All
three branches; not a release change.

## R3 — Routes, the moved paths and the old ones

**Decision**: `RegisterRoutes` (`internal/glance/images.go:83`) drops the seven Lightstack-only
routes and `POST /images/:id/stage`, and registers:

| Both values | `actual` only (`CacheMaintenance`) |
|---|---|
| `GET /info/import`, `GET /info/stores`, `GET /info/stores/detail` | `POST /cache/clean`, `POST /cache/prune` |
| `GET /cache`, `DELETE /cache`, `PUT /cache/:id`, `DELETE /cache/:id` | `GET /cache/nodes/:id` |

The old paths then answer as upstream's router does, from gin's own tree lookup
(`HandleMethodNotAllowed` is on for Glance, `cmd/lightstack/main.go:937`, and gin sets `Allow` from
every method tree that matches the path, `gin.go:738`):

| Request | Matches | Answer (upstream's) |
|---|---|---|
| `GET /v2/cache/images` | `PUT`/`DELETE /cache/:id` | `405`, `Allow` = `PUT`, `DELETE` |
| `DELETE /v2/cache/images` | `DELETE /cache/:id`, id `images` | `404` (not an image, not cached) |
| `PUT`/`DELETE /v2/cache/images/{id}` | nothing | `404` |
| `GET /v2/stores`, `GET /v2/stores/info` | nothing | `404` |
| `GET /v2/images/{id}/import` | `POST /images/:id/import` | `405`, `Allow: POST` |
| `POST /v2/images/{id}/stage` | `PUT /images/:id/stage` | `405`, `Allow: PUT` |
| `previous`: `POST /v2/cache/clean`, `/prune` | `PUT`/`DELETE /cache/:id` | `405`, `Allow` = `PUT`, `DELETE` |
| `previous`: `GET /v2/cache/nodes/{id}` | nothing | `404` |

Gin's static-over-parameter matching (gin ≥ 1.8; this repo pins v1.12.0) lets `/cache/clean`,
`/cache/prune` and `/cache/nodes/:id` coexist with `/cache/:id`.

Under `actual`, upstream answers any other method on the three new paths with `405` naming only their
own method (`router.py` registers a `reject_method_resource` per path; the `routes` replay shows the
static path wins over `/cache/{image_id}`). Gin would list `PUT`, `DELETE` from `/cache/:id` as well,
so the three paths get an explicit rejecting handler for the other methods: `Allow: POST` on clean and
prune, `Allow: GET` on nodes. One small helper registers it.

The order of methods in `Allow` follows gin's tree order, not upstream's string; RFC 9110 gives the
list no order, and tests compare it as a set.

**Rationale**: removing the routes makes upstream's answers fall out of the router, with no handler
per old path. A redirect or alias was rejected (no back-compat shims; `docs/UPGRADING.md` names the
moves).

## R4 — What Lightstack's cache is

**Decision**: the cache stays a record per image (`images.cached_at`, migration 046, now in the
baseline), shared by all nodes through the database. The cache needs no schema change.

| Field upstream returns | Lightstack |
|---|---|
| `cached_images[].image_id` | `images.id` |
| `cached_images[].size` | `images.size_bytes` |
| `cached_images[].last_accessed`, `last_modified` | `cached_at`, as **epoch seconds** (number) |
| `cached_images[].hits` | `0` |
| `queued_images` | `[]` |

- Epoch seconds, not RFC 3339: upstream's drivers store `REAL` timestamps and
  `openstack cached image list` passes them to `datetime.fromtimestamp`
  (`openstackclient/image/v2/cache.py:43`). Today's strings fail there.
- `hits` is `0`: upstream counts reads served from the cache; Lightstack's cache record serves no
  data (downloads always come from the store), so there are none to count. Counting downloads of a
  cached image instead would need a column and a write per download, to report something upstream
  does not mean. Rejected.
- `queued_images` is `[]`: `PUT /v2/cache/{id}` records the image as cached at once; nothing waits.
- **Clean** (`actual`): uncache every record whose image is not `active`. Nothing is ever "stalled"
  (no partial cache files). `200`, empty body.
- **Prune** (`actual`): while `SUM(size_bytes)` of cached images exceeds 10 GiB (upstream's default
  `image_cache_max_size`), uncache the one with the oldest `cached_at`; answer the count and the
  bytes. Done in one transaction: read the cached images ordered by `cached_at`, pick the prefix to
  drop in Go, `UPDATE … SET cached_at = NULL WHERE id = ANY($1)`.
- **Serialized** (upstream's `lockutils.synchronized`): clean and prune each run in
  `database.WithTx` after `database.AdvisoryLock(ctx, tx, "glance-cache")`, the one key for both and
  for clear, so a concurrent prune sees the other's result. On SQLite the immediate transaction is the
  lock.

**Alternatives**: making the cache real (node-local copies served on download) — not asked, and
Nova's per-node base images already are the boot path's cache; a configurable maximum — YAGNI
(spec Assumptions).

## R5 — The moved cache calls, in upstream's order

**Decision**, per `cached_images.py` (Hibiscus = Gazpacho for these four):

| Call | Order | Answers |
|---|---|---|
| `GET /v2/cache` | admin → list | `403`; `200` |
| `DELETE /v2/cache` | admin → target header (`''`, `cache`, `queue`, case-insensitive) → clear | `403`; `400` "If provided 'x-image-cache-clear-target' must be 'cache', 'queue' or empty string."; `204` |
| `PUT /v2/cache/{id}` | image lookup → admin → `active` → record | `404`; `403`; `400` "Only images with status active can be targeted for queueing"; `202` |
| `DELETE /v2/cache/{id}` | image lookup, `404` only if neither an image nor cached → admin → uncache | `404`; `403`; `204` |

Upstream's `clear_cache` computes counts, but its serializer answers `204` and writes no body
(`CachedImageSerializer.clear_cache`). The lookup for the per-image calls uses the caller's
visibility (`common.ImageVisibleSQL`), as upstream's repo does with the caller's context: a
non-administrator naming another project's private image gets `404`.

## R6 — Store discovery

**Decision**: `ImageStore.Stores()` (new, `pkg/storage/image_store.go`) returns the store ids in
order from the mode: `stub` → `["local"]` (what `GET /v2/stores` named in stub mode), otherwise the
comma-separated mode (`local`, `s3`, `local,s3`, `local,rbd`, …). The first is the default.

- `GET /v2/info/stores` → `{"stores": [{"id", "description", "default": "true"}]}`. `default` only on
  the first, as the **string** `"true"`, as upstream. Today's descriptions are kept ("Local filesystem
  store", "S3-compatible object store", "Ceph RBD store"); upstream emits `description` when one is
  configured, so it may be present. Today's `ListStores` lists `local` in every mode and misses `s3` in
  `rbd,s3`; deriving from the mode fixes both.
- `GET /v2/info/stores/detail` → the same, plus `type` (`file`, `s3`, `rbd`), `properties` (upstream's
  per-type keys, from Lightstack's real values: `file` → `data_dir`, `chunk_size` 65536,
  `thin_provisioning` false; `s3` → `s3_store_large_object_size`, `s3_store_large_object_chunk_size`
  from Lightstack's 128 MiB part size, `s3_store_thread_pools`; `rbd` → `chunk_size`, `pool`,
  `thin_provisioning` false, `fsid` null) and `weight` 0. Allowed to `admin` or `service`
  (`stores_info_detail` = `ADMIN_OR_SERVICE_ROLE`), `403` otherwise. `common.RoleService` is added
  beside `RoleAdmin` (`internal/common/roles.go`).
- Multi-store is always on (spec Edge Cases), so upstream's `404` "Multi backend is not supported at
  this site." is never sent.

## R7 — `prefer` on download

**Decision**:
- `ImageStore.DownloadImage(ctx, id, w)` becomes a call of a new
  `DownloadImageFrom(ctx, id, w, order []string)` with `order = nil` (the default order). The mode
  `switch` turns into a loop over the store order, one download function per store id. Same results
  for every mode as today.
- A store that has written any byte and then fails is not followed by the next one: the counting
  writer stops the fallback and the error stands. Today's fallback appends a second copy after a
  partial first one; the loop cannot keep that.
- `DownloadImageData` (`images.go:1185`), `actual` only: parse `prefer` as upstream (split on `,`,
  trim, drop empties); after the visibility lookup (`404`) and before the `active` check (`409`),
  refuse an id not in `Stores()` with `400` "Store '<name>' is not configured.". Order: the named
  stores, de-duplicated, then the rest in `Stores()` order. `previous` never reads the parameter.
- Authorization: whoever may download (upstream's `download_from_store` default is
  `ADMIN_OR_PROJECT_MEMBER_DOWNLOAD_IMAGE`, the same as `download_image`). No second check.

**Rationale**: one download path for both the default order and a preferred one (full DRY).

## R8 — An upload the client cuts short

**Decision**: the handlers wrap the request body in a reader that records the first read error that
is neither `io.EOF` nor `*http.MaxBytesError`. A failed store call whose body recorded such an error
is a client disconnect:

| Handler | `actual` | `previous` |
|---|---|---|
| `UploadImageData` | `400` "Client disconnected during chunked upload." | `503` "failed to upload image", as today |
| `StageImageData` | `400` "Client disconnected during chunked upload." | `400` "Failed to read image data", as today |

The image goes back to `queued` under both values, as today: upload's deferred rollback
(`images.go:1110`); stage never leaves `queued` before the body is read. Partial data: the local store
writes to a temp file and removes it on error; S3 spools to a local temp file, removed on error,
before it writes anything to the bucket; the stub keeps nothing. Unit tests assert no stored object
afterwards for the stub and for the local store, the latter with its root moved to `t.TempDir()`
through `paths.SetBase` before the store is built (`pkg/paths/paths.go:24`).

**Rationale**: upstream detects it in the uWSGI chunked reader; Go's server surfaces the same event as
a body read error (`io.ErrUnexpectedEOF` on a short `Content-Length` body, a reset connection, a
cancelled request context), chunked or not.

## R9 — `web-download`, for real

**Decision**: `ImportImage` (`internal/glance/import.go`) handles `web-download` in a new
`internal/glance/web_download.go`; every other method keeps today's path (FR-016).

1. Body: `method.uri` required (upstream's schema: `400` when missing).
2. Image lookup in the caller's project (`404`), then `409` unless `queued` ("Image needs to be in
   'queued' state to use 'web-download' method"), `409` without `container_format` or `disk_format`
   (upstream's messages).
3. URI check (R10): `400` "URI for web-download does not pass filtering: <uri>".
4. Claim (R12): `queued → importing`, recording this node and process; zero rows → `409`. No
   transaction is open from here until the finalise.
5. Lift the server's write deadline for this request:
   `http.NewResponseController(c.Writer).SetWriteDeadline(time.Time{})` (gin's writer unwraps,
   `response_writer.go:57`). The Glance server's `WriteTimeout` (300 s, `cmd/lightstack/main.go:953`)
   would otherwise close the connection before a long fetch's `202` (FR-021). Only this handler lifts
   it; every other request keeps the server's timeouts.
6. Fetch with the import client (R10); the response body passes through a cap reader that fails once
   more than `svc.uploadCap` bytes (10 GiB, the cap `PUT …/file` enforces) have been read, with or
   without `Content-Length`; then `svc.imageStore.UploadImage(ctx, id, body)` with the MD5 tee the
   upload path uses. A body shorter than its declared `Content-Length` fails the read with
   `io.ErrUnexpectedEOF` and a longer one is cut at it: `net/http` enforces the length, so no check of
   our own repeats upstream's `bytes_written != size`.
7. Success: the finalise shared with upload (R12), from `importing`. Failure: the undo shared with
   upload (R12): delete whatever the store holds, then return the image to `queued` compare-and-set,
   both detached from the request. The delete runs under the store's own deadline (the S3 backend's
   5 s metadata timeout; the local store removes files), the reset under the database's lock wait
   plus 1 s (`database.LockWait`, R12).
8. Answer `202`, empty body, after 7 (FR-021, constitution register entry 6). Upstream answers before
   the fetch; the status code, the body and the end state are the same. The fetch runs under
   `context.WithoutCancel` of the request's context, so a client that stops waiting does not cancel
   it, as upstream's task runs whatever its client does.

**Alternatives**: a background fetch answering `202` at once, as upstream — rejected: an async worker
(Article II, Forbidden Patterns). Spooling to a temp file before the store — rejected: doubles the
disk traffic for nothing the cap reader does not already give. Raising the server-wide
`WriteTimeout` — rejected: it would lift the deadline for every request to protect one.

## R10 — The import filter and the import client

**Decision**, upstream's `import_filtering_opts` defaults and `resolve_pinned_address`, in
`web_download.go`:

- **Scheme** `http` or `https`; **port** explicit or default, one of 80, 443.
- **Host**: an IP only in standard notation (`netip.ParseAddr`, which refuses `2130706433`,
  `0x7f000001`, `017700000001`, `127.1`); a string of digits and dots that is not an IP is refused; a
  name must resolve (`net.Resolver.LookupNetIP`, 1 s).
- **Addresses**: every resolved address, IPv4-mapped IPv6 unwrapped; loopback and link-local refused,
  as upstream; unspecified (`netip.Addr.IsUnspecified`: `0.0.0.0`, `::`) refused too (FR-022,
  constitution register entry 7: Linux connects an unspecified destination to the local host, which
  upstream's loopback rule exists to prevent); private ranges allowed. No address left → refused.
- **Pinning**: the import client's `DialContext` re-runs the address step for the host it is asked
  to dial and dials only an allowed address. Every connection — the first and every redirect's — is
  therefore pinned to an address that passed, which closes the DNS-rebinding window as upstream's
  `_PinnedHTTPConnection` does. TLS still verifies the URL's host name.
- **Redirects**: `CheckRedirect` applies the scheme, port and host checks to each `Location` before it
  is followed (upstream's `SafeRedirectHandler`); at most 10 hops, Go's default.
- `Transport.Proxy = nil`: an environment proxy would dial on the import's behalf and bypass the pin.
- `Transport.DisableCompression = true`: by default Go asks for gzip and decodes the body silently,
  so a source that compresses would be stored as other bytes, with another checksum, than upstream's
  client (which sends no `Accept-Encoding`) stores. With it, the bytes stored are the bytes sent
  (FR-014).
- `Transport.DisableKeepAlives = true`: each connection closes after its response, as upstream's
  urllib client, which sends `Connection: close`. A pool keeps idle connections per host and, by
  default, without a total limit or an expiry; the client lives as long as the service, so every host
  a tenant ever named, failed imports included, would keep a socket open.
- **Logging**: a failed or refused import logs its source as scheme, host, port and path only
  (`redactedSource`), and the URI inside a logged `url.Error` the same way (`redactedError`): user
  information, query and fragment carry a source's credentials (a basic-auth password, a presigned
  signature or token), and the client's errors keep the query. The `400` answers still quote the URI,
  as upstream's: they go to the caller who sent it.
- **Timeouts** (Article III): 1 s each for dial, TLS handshake and response headers, and 1 s for each
  wait for the body's next bytes (`stallGuard`: a timer armed around each read cancels the fetch
  alone, so a slow store is no stall). The body as a whole is bounded by the cap, not by a deadline,
  as the S3 transport bounds first byte but not body, and outlives a client that stops waiting (R9
  step 8) (`pkg/storage/image_store.go:236`). Upstream's client sets no read timeout, but its fetch
  runs in a background task; here a silent source would hold the request and the image's claim.
- **Test seam**: the service's `importFilter` is a pointer whose `allowedHosts` and `allowedPorts`
  mirror upstream's `allowed_hosts` and `allowed_ports`: a listed host is exempt from the address
  rules, a listed port allowed. Production lists no host and the ports 80 and 443; unit tests admit
  their `httptest` servers. No configuration reads them.

**Rationale**: upstream's rules, defaults and order, plus the one refusal FR-022 adds. No setting
(spec Assumptions).

## R11 — `import_from` in `POST /v2/tasks`

**Decision**: `CreateTask` (`internal/glance/tasks.go`), when `type == "import"`, validates
`input.import_from` before inserting, with upstream's messages (`common/scripts/utils.py`):

| `import_from` | Answer |
|---|---|
| missing or empty | `400` "Invalid location: <value>" |
| `file:///…`, `filesystem:///…` | `400` "File based imports are not allowed. Please use a non-local source of image data." |
| another non-http(s) scheme | `400` "The given uri is not valid. Please specify a valid uri from the following list of supported uri ['http']" |
| http(s) failing R10 | `400` "URI for legacy import task does not pass filtering: <uri>" |

The task is still only recorded; running it remains a bug-ticket gap. Other task types are unchanged.

## R12 — A process that stops mid-write

**Finding**: an upload holds the image in `saving` between two short updates around the store write,
and `web-download` holds it in `importing` (R9) the same way. That is Article II's reservation around
external work, whose fourth limit requires the node that made a reservation to correct it when its
process stops. Images have no correction today: a crash during `PUT …/file` leaves the image in
`saving` for good.

**Decision**: one owner registry for the whole process, shared by Block Storage and Image, and a sweep
per service (FR-020).

- **`internal/reservation`** (new package) takes over what `internal/cinder/reservation_owner.go`
  holds today, unchanged in behaviour: `type Owner struct` with `ID`, `Node`, `Register(ctx)`,
  `Heartbeat(ctx)` (the loop), `Stop()`, `StaleCutoff(now)`, the 30 s heartbeat and 60 s stale
  window, the re-registration when the row was deleted, and `PruneStopped(ctx)` (the
  `DELETE FROM reservation_owners …` now at the end of Cinder's sweep). One pass is
  `Sweep(ctx, sweeps ...func(context.Context))`: every sweep, then `PruneStopped` — once per pass,
  after every sweep, so one service's prune never races another's sweep. `RunSweeps(ctx, sweeps...)`
  calls `Sweep` every stale window until its context ends.
- **`main`** builds one `Owner` (node name, `uuid`), registers it (fatal on failure, as today), starts
  the heartbeat, hands it to `cinder.NewService` and `glance.NewService`, calls `owner.Sweep` with both
  services' sweeps synchronously before the listeners open, then `owner.RunSweeps` in the background,
  and stops the sweeper and then the heartbeat on shutdown. Cinder's `RegisterReservationOwner`,
  `StartReservationHeartbeat`, `StopReservationHeartbeat`, `RunReservationSweeper` and `OwnerID` go;
  its sweep reads the cutoff and ids from the owner.
- **Images** gain `reserved_by` and `reserved_owner` (`text`, nullable; one migration fragment pair,
  the types of `volumes`). The claim (`queued → saving`, `queued → importing`) writes both; the
  finalise (`→ active`) and the undo (`→ queued`) clear both. One claim helper and one finalise helper
  serve upload and `web-download` (`claimImageData`, `finishImageData`, `abandonImageData`).
- **Glance's sweep**: one statement, `UPDATE images SET status = 'killed', reserved_by = NULL,
  reserved_owner = NULL WHERE status IN ('saving', 'importing') AND reserved_by = node AND
  reserved_owner IS NOT NULL AND reserved_owner <> self AND reserved_owner NOT IN (live owners)`. It
  leaves the stored data where it is: deleting the image reclaims it, as for any image
  (`DeleteImage` already removes the store's data, `images.go:757`). This is the reservation rule's
  fourth limit as written — the row goes to its failed state, the partial result is reclaimed when the
  resource is deleted — with upstream's failed state for an image, `killed` ("an error occurred during
  the upload of an image's data; the image is not readable"). Upstream itself leaves such an image in
  `saving`/`importing` until an operator deletes it, so `killed` is a divergence: constitution register
  entry 8.
- **Why a terminal state, not `queued`**: a stale heartbeat cannot tell a stopped process from a live
  one that only missed beats. Were the image `queued` again, a second process could claim it and start
  writing while the first still writes; the first one's undo would then delete the second's data.
  `killed` accepts no claim, so only the original writer can ever touch the data again.
- **The undo** (`abandonImageData`): delete the stored data, then `from → queued` compare-and-set on
  status and owner. When the sweep has already set the image `killed`, the reset matches no row and the
  image stays `killed`; the data delete was harmless, because no other writer can hold a `killed` image.
- **The undo's own failure**: the reset is a database write and can fail too — a write lock held past
  the lock wait, an outage. Its deadline is the database's bounded lock wait plus one second
  (`database.LockWait`, constitution Article III: 5 s on SQLite), not a shorter one of its own, so
  ordinary contention no longer defeats it. What still fails leaves the image claimed by a live
  process, which the stopped-owner statement never reaches. So each request holds its image in the
  process's `writeHolds` from before the claim until it returns, after its undo, and the sweep's
  second step (`returnLeftoverClaims`) reads this process's own claims on this node and resets those no
  request holds: `→ queued`, the state the undo meant, compare-and-set on status and owner. The check
  that no request holds a claim and the reset run under the holds' lock (`writeHolds.withUnheld`), and
  a request holds its image before it claims it, so no request claims an image between the two. The
  lock is needed: the claims are read before it, and the owner names the process, not the write, so a
  claim read while its request still wrote, whose undo then succeeded, could otherwise be claimed again
  by a retry of the same process and reset under it. The reset is bounded like an undo's
  (`database.LockWait`), since requests starting or ending a write wait for it, and the lock is taken
  only when there are claims to check. Here, unlike a stopped owner's claim, `queued` is safe, because
  the process knows no request of its own still writes. The data is left alone: the undo already deleted it, the next write
  replaces whatever a failed delete left, and deleting it in the sweep could race that write. Holds are
  counted, so a request whose claim fails never releases another's hold on the same image
  (constitution Article II, limit 4, as refined 2026-12-21).
- A process that only missed its beats and then finishes meets a `killed` image: its finalise matches
  no row (status and owner no longer match), it answers as a failed write and runs the undo, as
  Cinder's `abandonVolume` does for an errored volume.
- A user who deletes the `killed` image while a lapsed writer still writes removes the row and the
  data; the writer's late finalise then fails, and its undo deletes whatever it left behind.

**Alternatives**: a sweep of Glance's own with a second heartbeat — rejected: two registries of one
process's liveness. Recording the gap and deferring it — rejected: the reservation exception's
fourth limit is a MUST.

## R13 — Tests

- **Unit, both values** (`apiversiontest.Entries`):
  - version documents (`version_documents_test.go`);
  - the route table, every old path and its `Allow` set (new `routes_test.go`, no database: it asserts
    only answers the router gives before any handler runs);
  - cache list, clear, prefetch, delete, clean, prune, nodes, authorization and order (new
    `cache_api_test.go`, database);
  - store discovery for each mode (new `stores_test.go`, through the `pkg/storage` seam below);
  - `prefer` in stub mode (new `download_prefer_test.go`); the order across stores is tested in
    `pkg/storage`;
  - disconnect on upload and stage, stub and local store (`upload_disconnect_test.go`);
  - the import filter table (`web_download_filter_test.go`, no network but the resolver);
  - `web-download` end to end against `httptest` servers (`web_download_test.go`): success, cap
    without `Content-Length`, a short body against its `Content-Length`, a gzip-encoded source stored
    as sent, a fetch outlasting a lowered server write timeout still answered `202`, redirect to
    loopback, redirect to an encoded IP, failure leaving `queued` and no data;
  - `import_from` (`tasks_import_from_test.go`).
- **`pkg/storage`**: `Stores()` per mode; `DownloadImageFrom` order and the partial-write stop.
  Both through an unexported constructor that takes the store table (id → download function) and the
  mode, so no test needs S3 settings or `/var/lib/lightstack`; `NewImageStore` builds that table.
- **`internal/reservation`**: Cinder's owner test moves with the code (re-registration), plus
  registration, stale window and prune; `Sweep` runs every sweep, then prunes; `RunSweeps` calls it
  per tick.
- **Interrupted writes** (`internal/glance/sweep_db_test.go`): a `saving` and an `importing` image
  claimed by a stopped owner of this node become `killed` with their claim cleared and their data
  still stored; deleting one reclaims the data; an upload or import on a `killed` image answers
  `409`; one claimed by a live owner, by this process, or by another node is untouched; a finalise
  after the sweep matches no row, and the undo then leaves the image `killed`.
- **Contract** (`test/contract/glance/`, gophercloud v1.14.1, expectations read from the entry
  `LIGHTSTACK_API_VERSION` selects): `cache_test.go` moves to `/v2/cache`; `import_test.go` stages with
  `imagedata.Stage` (`PUT`) and reads `imageimport.Get` (`/v2/info/import`); `tasks_test.go` reads
  `/v2/info/stores`; new `cache_maintenance_test.go` (clean, prune, nodes per value) and
  `release_paths_test.go` (old paths, `POST` stage); `web-download` refusals (loopback, encoded IP);
  `upload_disconnect_test.go`: a raw TCP connection sends `PUT …/file` headers with
  `Content-Length: 100`, 3 bytes, then closes; the image reads `queued` (the status is not
  observable: the client is gone).
  The success path needs a source the server reaches on a non-loopback address; it is covered by the
  unit tests and the quickstart, not CI.
- CI already runs the contract jobs once per value (SPEC-036).

## R14 — Documentation

`docs/compatibility/OPENSTACK_COMPATIBILITY_REPORT.md` (Image per value), `docs/UPGRADING.md` (moved
paths, `POST …/stage` refused, cache time fields now numbers, `web-download` now fetches and answers
once the image is imported, images left `saving`/`importing` by a stopped process become `killed`),
`docs/blueprint.md` and `docs/testing/BLUEPRINT_TEST_COVERAGE.md` (old paths), `CLAUDE.md` (active
technologies).

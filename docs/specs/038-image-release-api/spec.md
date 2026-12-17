# Feature Specification: Image — API of the actual and previous OpenStack release

**Feature Branch**: `feature/678`
**Created**: 2026-12-17
**Status**: Draft
**Input**: GitHub issue cobaltcore-dev/cloud-storage#678, "[FEAT] - lightstack - Image: API of the
actual and previous OpenStack release" (part of epic #672, depends on #673 / SPEC-036)

## Context

SPEC-036 gave Lightstack one setting, `api_version`, that picks the OpenStack release the APIs
present, and one version table every service reads. Both entries start at today's values: Image
advertises a single version, `v2.9`, `CURRENT`. This feature brings Image to the API of both
releases and records the evidence.

| `api_version` | OpenStack release | Image API, `CURRENT` |
|---|---|---|
| `actual` | 2026.2 Hibiscus | `v2.18` |
| `previous` | 2026.1 Gazpacho | `v2.17` |

Upstream's version list depends on two settings (`glance/api/versions.py`): the image cache
(`image_cache_dir`) and multiple stores (`enabled_backends`). Lightstack serves the cache API and
several stores, so its list is upstream's for cache **on** and multiple stores **on**, in upstream's
order:

| Position | Gazpacho (`previous`), 18 entries | Hibiscus (`actual`), 19 entries |
|---|---|---|
| 1 | `v2.16` SUPPORTED | `v2.18` **CURRENT** |
| 2 | `v2.15` SUPPORTED | `v2.17` SUPPORTED |
| 3 | `v2.14` SUPPORTED | `v2.16` SUPPORTED |
| 4 | `v2.13` SUPPORTED | `v2.15` SUPPORTED |
| 5 | `v2.12` SUPPORTED | `v2.14` SUPPORTED |
| 6 | `v2.11` SUPPORTED | `v2.13` SUPPORTED |
| 7 | `v2.10` SUPPORTED | `v2.12` SUPPORTED |
| 8 | `v2.9` SUPPORTED | `v2.11` SUPPORTED |
| 9 | `v2.8` SUPPORTED | `v2.10` SUPPORTED |
| 10 | `v2.17` **CURRENT** | `v2.9` SUPPORTED |
| 11 | `v2.7` SUPPORTED | `v2.8` SUPPORTED |
| 12–18 / 12–19 | `v2.6` … `v2.0` SUPPORTED | `v2.7` … `v2.0` SUPPORTED |

Gazpacho places its `CURRENT` entry after the multi-store block, because `v2.17` is appended for
both cache settings; Hibiscus moves it to the top of the cache block. The entries `v2.16` … `v2.8`
and `v2.7` … `v2.0` are the same in both releases and are written once. `v2.17` differs in status.

### How each endpoint was checked

Source, not release notes. `openstack/glance` was cloned at three branches and diffed pairwise:

| Branch | Commit |
|---|---|
| `stable/2025.2` (Flamingo, baseline) | `81321ed90e19aa77b685fefe6713525fc4d38ef3` |
| `stable/2026.1` (Gazpacho) | `6bf3a040560c8798b7f245848caaa8b60c490289` |
| `stable/2026.2` (Hibiscus) | `ed8e197bfae14b18c7a788f4b2c38220ef7737e0` |

Flamingo → Gazpacho is the change `previous` must carry; Gazpacho → Hibiscus is what `actual` adds
on top. A difference Lightstack already had against Flamingo is an existing gap, not a release
change, and goes to the epic's separate bug ticket.

Every non-test file under `glance/api/`, `glance/policies/`, `glance/common/` and the import flows
that differs was read, and the router was replayed with the `routes` library to settle which handler
answers a path. Outside the API surface the differences are internal (eventlet removal, uWSGI
support, a database lock retry, S3 credential URL parsing, docs and metadef seed files Lightstack does
not load). The API-visible ones:

| Release | Upstream change | Source | Applies to Lightstack |
|---|---|---|---|
| Gazpacho | Image create: properties an operator's `schema-image.json` lists as `required` are mandatory | `api/v2/images.py` `get_schema`, `load_custom_properties` | No — Lightstack has no operator property schema; upstream's shipped schema lists none |
| Gazpacho | Upload: data a store refuses as invalid answers `400` (was `500`) and the image returns to `queued` | `api/v2/image_data.py` `upload` | No — no Lightstack store raises that refusal |
| Gazpacho | `glance-download` and location hashing bounded by `image_size_cap` | `async_/flows/_internal_plugins/glance_download.py`, `location_import.py` | No — families not implemented |
| Hibiscus | `v2.18` `CURRENT` with the cache on | `api/versions.py`, `api/middleware/version_negotiation.py` | **Yes** — `actual` |
| Hibiscus | `POST /v2/cache/clean`: clean invalid and stalled cache entries; `200`, empty body; admin-only (`cache_clean`) | `api/v2/router.py`, `api/v2/cached_images.py` `clean_cache`, `policies/cache.py` | **Yes** — `actual` |
| Hibiscus | `POST /v2/cache/prune`: drop least recently used entries while the cache exceeds its maximum; `200`, `{"total_files_pruned": n, "total_bytes_pruned": n}`; admin-only (`cache_prune`) | `cached_images.py` `prune_cache`, `image_cache/__init__.py` `prune` | **Yes** — `actual` |
| Hibiscus | `GET /v2/cache/nodes/{image_id}`: policy first (`list_cached_nodes`, admin → else `403`), then `409` "Centralized caching is not enabled" unless the `centralized_db` driver runs, then the image lookup | `cached_images.py` `get_cached_nodes`, `policies/image.py` | **Yes** — `actual`; Lightstack has no centralized cache driver, so an administrator always gets `409` |
| Hibiscus | `GET /v2/images/{id}/file?prefer=<store>,…`: the named stores are tried first, the rest after; each must be configured, else `400`; `400` when multiple stores are off; policy `download_from_store` (whoever may download) | `api/v2/image_data.py` `download`, `_validate_stores`, `_filter_locations_by_stores` | **Yes** — `actual` |
| Hibiscus | A client that disconnects while sending chunked image data gets `400` "Client disconnected during chunked upload." (was `500`); the image returns to `queued` | `common/wsgi.py` `_UWSGIChunkFile.read` | **Yes** — `actual` (FR-011) |
| Hibiscus | Quota pre-check uses `x-openstack-image-size` on `PUT …/file` and `PUT …/stage` | `image_data.py` `upload`, `stage` | No — Lightstack enforces no per-project image quota (upstream's default, `use_keystone_limits = False`, does neither) |
| Hibiscus | GPT/MBR safety checks fatal by default (`gpt_safety_checks_nonfatal = []`) | `common/config.py`, `location.py`, `plugins/image_conversion.py` | No — Lightstack runs no format safety checks at all (a Flamingo-era gap, bug ticket) |
| Hibiscus | `415` on image `PATCH` and on upload carries the real reason ("Image PATCH expects Content-Type one of: …") | `api/v2/images.py`, `image_data.py` | No — Lightstack answers no `415` on these paths (a Flamingo-era gap, bug ticket) |
| Hibiscus | Filesystem store timeout → `503` | `images.py`, `image_data.py` | No — off by default upstream; Lightstack's store has no such option |
| Hibiscus | Parallel multi-store import, per-store `image_locations` status | `async_/flows/parallel_api_image_import.py` | No — Lightstack imports to one store |
| Hibiscus | Legacy policy fallback no longer keyed on `enforce_scope` | `api/v2/policy.py`, `image_members.py` | No — reached only with `enforce_new_defaults = False`; upstream defaults it to `True` |

The security fixes the issue lists under "both releases" — `web-download` bounded by
`image_size_cap` without `Content-Length` (bug 2160020), redirect validation and refusal of encoded
IP addresses (bug 2138602), `import_from` held to the same rules in `POST /v2/tasks` (bug 2152110),
service-token roles no longer granting property-protection access (bug 2175111) — are present on all
three branches, Flamingo included (backports). By the epic's rule they are existing gaps, not release
changes. Lightstack's `web-download` fetches nothing today, so none of them can be met by a fix to the
fetch; the clarification brings `web-download` in, with upstream's checks, for both values (FR-014,
FR-015). Bug 2175111 has nothing to tighten: Lightstack has no property-protection rules.

### Per-endpoint result

Result per release, relative to the release before it. "Unchanged" means the upstream source for
the path, method, parameters, bodies, status codes and policy is identical.

| Endpoint | Gazpacho (`previous`) | Hibiscus (`actual`) |
|---|---|---|
| `GET /` | **changed** — the 18-entry list (FR-001) | **changed** — the 19-entry list (FR-001) |
| `GET /v2` | **changed** — names `v2.17` (FR-002) | **changed** — names `v2.18` (FR-002) |
| `GET /v2/images` | unchanged | unchanged |
| `POST /v2/images` | changed upstream, not applicable¹ | unchanged |
| `GET /v2/images/{image_id}` | unchanged | unchanged |
| `DELETE /v2/images/{image_id}` | unchanged | changed upstream, not applicable² |
| `PATCH /v2/images/{image_id}` | unchanged | changed upstream, not applicable³ |
| `PUT /v2/images/{image_id}/file` | changed upstream, not applicable⁴; interrupted write corrected (FR-020) | **changed** — disconnect (FR-011), FR-020; rest not applicable²³⁵ |
| `GET /v2/images/{image_id}/file` | unchanged | **changed** — `prefer` (FR-008–FR-010) |
| `POST /v2/images/{image_id}/stage` | **removed** — absent upstream, all releases (FR-012) | **removed** (FR-012) |
| `PUT /v2/images/{image_id}/stage` | unchanged | **changed** — disconnect (FR-011); rest not applicable²⁵ |
| `POST /v2/images/{image_id}/import` | unchanged⁶; `web-download` made real (FR-014, FR-020, FR-021); upstream's checks (FR-023) | changed upstream, not applicable⁷; `web-download` made real (FR-014, FR-020, FR-021); upstream's checks (FR-023) |
| `GET /v2/images/{image_id}/import` | **moved** to `GET /v2/info/import`⁸ | **moved**⁸ |
| `POST /v2/images/{image_id}/members` | unchanged | unchanged⁹ |
| `GET /v2/images/{image_id}/members` | unchanged | unchanged |
| `GET /v2/images/{image_id}/members/{member_id}` | unchanged | unchanged |
| `PUT /v2/images/{image_id}/members/{member_id}` | unchanged | unchanged |
| `DELETE /v2/images/{image_id}/members/{member_id}` | unchanged | unchanged |
| `PUT /v2/images/{image_id}/tags/{tag}` | unchanged | unchanged |
| `DELETE /v2/images/{image_id}/tags/{tag}` | unchanged | unchanged |
| `POST /v2/images/{image_id}/actions/deactivate` | unchanged | unchanged⁹ |
| `POST /v2/images/{image_id}/actions/reactivate` | unchanged | unchanged⁹ |
| `GET /v2/schemas/image` | unchanged¹ | unchanged |
| `GET /v2/schemas/images` | unchanged | unchanged |
| `GET /v2/schemas/member` | unchanged | unchanged |
| `GET /v2/schemas/members` | unchanged | unchanged |
| `GET /v2/schemas/metadefs/namespace` | unchanged | unchanged |
| `GET /v2/schemas/metadefs/namespaces` | unchanged | unchanged |
| `GET /v2/schemas/metadefs/resource_type` | unchanged | unchanged |
| `GET /v2/schemas/metadefs/resource_types` | unchanged | unchanged |
| `GET /v2/schemas/metadefs/object` | unchanged | unchanged |
| `GET /v2/schemas/metadefs/objects` | unchanged | unchanged |
| `GET /v2/schemas/metadefs/property` | unchanged | unchanged |
| `GET /v2/schemas/metadefs/properties` | unchanged | unchanged |
| `GET /v2/schemas/metadefs/tag` | unchanged | unchanged |
| `GET /v2/schemas/metadefs/tags` | unchanged | unchanged |
| `POST /v2/tasks` | unchanged⁶; `import_from` checked (FR-015) | unchanged⁶; `import_from` checked (FR-015) |
| `GET /v2/tasks` | unchanged | unchanged |
| `GET /v2/tasks/{task_id}` | unchanged | unchanged |
| `GET /v2/stores` | **moved** to `GET /v2/info/stores`⁸ | **moved**⁸ |
| `GET /v2/stores/info` | **moved** to `GET /v2/info/stores/detail`⁸ | **moved**⁸ |
| `GET /v2/metadefs/namespaces` | unchanged | unchanged |
| `POST /v2/metadefs/namespaces` | unchanged | unchanged |
| `GET /v2/metadefs/namespaces/{namespace_name}` | unchanged | unchanged |
| `PUT /v2/metadefs/namespaces/{namespace_name}` | unchanged | unchanged |
| `DELETE /v2/metadefs/namespaces/{namespace_name}` | unchanged | unchanged |
| `GET /v2/metadefs/resource_types` | unchanged | unchanged¹⁰ |
| `GET /v2/cache/images` | **moved** to `GET /v2/cache`⁸ | **moved**⁸ |
| `DELETE /v2/cache/images` | **moved** to `DELETE /v2/cache`⁸ | **moved**⁸ |
| `PUT /v2/cache/images/{image_id}` | **moved** to `PUT /v2/cache/{image_id}`⁸ | **moved**⁸ |
| `DELETE /v2/cache/images/{image_id}` | **moved** to `DELETE /v2/cache/{image_id}`⁸ | **moved**⁸ |
| `GET /v2/info/import` | moved in (FR-013) | moved in (FR-013) |
| `GET /v2/info/stores` | moved in (FR-013) | moved in (FR-013) |
| `GET /v2/info/stores/detail` | moved in (FR-013) | moved in (FR-013) |
| `GET /v2/cache` | moved in (FR-013) | moved in (FR-013) |
| `DELETE /v2/cache` | moved in (FR-013) | moved in (FR-013) |
| `PUT /v2/cache/{image_id}` | moved in (FR-013) | moved in (FR-013) |
| `DELETE /v2/cache/{image_id}` | moved in (FR-013) | moved in (FR-013) |
| `POST /v2/cache/clean` | — (absent; `405`, FR-007) | **added** (FR-004) |
| `POST /v2/cache/prune` | — (absent; `405`, FR-007) | **added** (FR-005) |
| `GET /v2/cache/nodes/{image_id}` | — (absent; `404`, FR-007) | **added** (FR-006) |

1. Required custom properties come only from an operator's `schema-image.json`; Lightstack has none,
   and upstream's shipped one lists no `required`. Without it, the create path and the image schema
   are unchanged.
2. Filesystem store timeout `503` — off by default upstream, no such option in Lightstack.
3. The `415` reason text, on a `415` Lightstack does not send (Flamingo-era gap, bug ticket). The
   locations change in the same handler belongs to a family Lightstack does not implement.
4. The store "invalid data" `400`; no Lightstack store raises that refusal.
5. The `x-openstack-image-size` quota pre-check; Lightstack enforces no per-project image quota.
6. Upstream's import flows changed internally (the size handed to the store, `web-download` size
   accounting). The `web-download`, redirect, encoded-IP and `import_from` fixes are on all three
   branches, so no release change; Lightstack's `web-download` fetched nothing, and is made real for
   both values by the clarification (FR-014, FR-015).
7. Parallel multi-store import and strict GPT/MBR checks; Lightstack imports to one store and runs no
   format safety check.
8. A Lightstack-only path: upstream has no route for it on any branch. Upstream serves the same
   function at another path; the function moves there, with upstream's answer, for both values, and
   the old path answers as upstream answers it (FR-013). Introduced 2026-03-11/12 (`6dbb01e` stores,
   `32d2b28` import methods and `POST` stage, `0cb0419` cache), each with contract tests that call the
   Lightstack path; no plan names them.
9. Upstream's legacy-policy fallback changed; it is reached only with `enforce_new_defaults = False`.
10. Upstream's metadef seed files changed (`OS::Compute::CPUMode` dropped, `amd-sev-snp` added to
    `hw_memory_encryption_model`); Lightstack loads no seed namespaces.

The 51 endpoints of the issue's list plus the 3 added and the 7 moved in: **2 changed for both values
(version documents), 2 changed for both values by the clarification (`web-download`, `import_from`),
3 changed for `actual` (file download, file upload, stage), 3 added for `actual`, 1 removed (FR-012),
7 moved to upstream's paths (FR-013), the rest unchanged or not applicable.**

## Clarifications

### Session 2026-12-17

- Q: Seven Lightstack-only paths have an upstream equivalent at another path (cache ×4 →
  `/v2/cache…`, stores ×2 → `/v2/info/stores…`, import methods → `/v2/info/import`). What happens to
  them in this feature? → A: Move all seven to upstream's paths, with upstream's answers, for both
  values; the old paths answer as upstream answers them (FR-013).
- Q: Lightstack's `web-download` import never fetches the source — it marks the image `active` with no
  data — and `POST /v2/tasks` stores a task that never runs. Upstream's size cap, redirect and
  encoded-IP checks are on all three branches. The issue asks that an over-cap `web-download` without
  `Content-Length` fail under both values. → A: Implement `web-download` for real with upstream's
  checks, for both values, and hold `import_from` in `POST /v2/tasks` to the same URI rules (FR-014,
  FR-015). `glance-direct` staging stays a gap for the bug ticket.
- Q: Under `previous`, what answers `POST /v2/cache/clean` and `POST /v2/cache/prune`? The issue says
  `404`; Gazpacho's router matches both against `/cache/{image_id}`, which allows only `DELETE` and
  `PUT`, and answers `405` with `Allow: DELETE, PUT` (replayed with the `routes` library). → A: `405`
  with `Allow: DELETE, PUT`, as Gazpacho's source; the issue's acceptance criterion is corrected
  (FR-007).

## User Scenarios & Testing *(mandatory)*

### User Story 1 - A client discovers the right Image version for the release (Priority: P1)

A client — the OpenStack CLI, Terraform's provider, Horizon — reads Image's version document and
negotiates against it. Under `previous` it reads Gazpacho's list with `v2.17` `CURRENT`; under
`actual` Hibiscus's with `v2.18` `CURRENT`. Today both read a single `v2.9`, so a client that checks
for `v2.14`+ (the cache API) or `v2.8`+ (multiple stores) believes Lightstack has neither.

**Why this priority**: Every other story is announced by it. A client that reads the wrong version
does not try the features this feature adds.

**Independent Test**: Read `GET /` and `GET /v2` under each value and compare with the tables in
Context, entry by entry and in order.

**Acceptance Scenarios**:

1. **Given** `previous`, **When** a client reads `GET /`, **Then** it lists the 18 Gazpacho entries in
   upstream's order, `v2.17` the only `CURRENT` one, each with a `self` link to `…/v2/`.
2. **Given** `actual`, **When** a client reads `GET /`, **Then** it lists the 19 Hibiscus entries in
   upstream's order, `v2.18` the only `CURRENT` one.
3. **Given** either value, **When** a client reads `GET /v2`, **Then** it names that value's `CURRENT`
   version.

---

### User Story 2 - An operator maintains the image cache through the API (Priority: P1)

With `actual`, an administrator cleans the cache (`POST /v2/cache/clean`) and prunes it to its
maximum size (`POST /v2/cache/prune`, answered with the files and bytes removed), as Hibiscus added in
place of the deprecated `glance-cache-cleaner` and `glance-cache-pruner` tools. Asking which nodes
hold an image (`GET /v2/cache/nodes/{image_id}`) answers as upstream does without a centralized
cache: `409`. Under `previous` none of the three exists, as in Gazpacho.

**Why this priority**: The only new endpoints in the two releases inside a family Lightstack
implements, and admin-gated — a wrong gate lets any member flush or shrink a deployment-wide cache.

**Independent Test**: Call each of the three as an administrator and as a member, under each value.

**Acceptance Scenarios**:

1. **Given** `actual` and an administrator, **When** they call `POST /v2/cache/clean`, **Then** `200`
   with an empty body.
2. **Given** `actual`, cached images totalling more than the cache maximum, and an administrator,
   **When** they call `POST /v2/cache/prune`, **Then** `200` with `total_files_pruned` and
   `total_bytes_pruned`, the least recently cached images are no longer cached, and what remains fits
   the maximum.
3. **Given** `actual` and cached images within the maximum, **When** an administrator prunes,
   **Then** `200` with both counts `0`, and nothing changes.
4. **Given** `actual` and a non-administrator, **When** they call either, **Then** `403`, nothing
   changes.
5. **Given** `actual`, **When** an administrator calls `GET /v2/cache/nodes/{image_id}` — for an
   existing image or not — **Then** `409` "Centralized caching is not enabled"; **When** a
   non-administrator does, **Then** `403`.
6. **Given** `previous`, **When** anyone calls `GET /v2/cache/nodes/{image_id}`, **Then** `404`;
   **When** anyone calls either `POST`, **Then** `405` with `Allow: DELETE, PUT`, nothing changes.

---

### User Story 3 - A consumer prefers a store when downloading (Priority: P2)

With `actual`, a client downloading image data names the stores it prefers
(`GET /v2/images/{id}/file?prefer=s3,local`). Lightstack reads from the named stores first, in the
order given, then from the others. A store that is not configured is refused with `400`. Under
`previous` the parameter means nothing, as in Gazpacho: the download proceeds as without it.

**Why this priority**: A Hibiscus change on an endpoint Lightstack implements; it matters on hybrid
storage (`local,s3`, `local,rbd`, `rbd,s3`), where the primary store may be slower than a fallback.

**Independent Test**: On a hybrid store, download with `prefer` naming the fallback store, with an
unknown store, and without the parameter, under each value.

**Acceptance Scenarios**:

1. **Given** `actual`, storage `local,s3` and an image held in both, **When** a client downloads with
   `prefer=s3`, **Then** the bytes are read from `s3` first, and the download succeeds with the same
   bytes as without the parameter.
2. **Given** `actual` and a named store that holds no copy, **When** the client downloads, **Then** the
   other stores are tried, and the download succeeds if any holds it.
3. **Given** `actual`, **When** `prefer` names a store that is not configured, **Then** `400` "Store
   '<name>' is not configured.", and no data is sent.
4. **Given** `previous`, **When** a client downloads with any `prefer` value, unknown stores included,
   **Then** the answer is the same as without the parameter.
5. **Given** either value and a caller who may not download the image, **When** they send `prefer`,
   **Then** the answer is the one they get without it.

---

### User Story 4 - An interrupted upload leaves a clean image behind (Priority: P2)

With `actual`, a client that disconnects while sending image data (`PUT …/file` or `PUT …/stage`) is
answered as a client error (`400`), as Hibiscus; under either value the image returns to `queued` so
the upload can be retried.

**Why this priority**: The image state is what clients act on afterwards; the status is read only by
logs and proxies, since the client is gone.

**Independent Test**: Start an upload, cut the connection midway, read the image back and the
server's recorded status, under each value.

**Acceptance Scenarios**:

1. **Given** `actual`, **When** the client disconnects mid-upload, **Then** the request is recorded as
   `400` "Client disconnected during chunked upload." and the image is `queued`.
2. **Given** `previous`, **When** the client disconnects mid-upload, **Then** the image is `queued`, and
   the answer is today's.
3. **Given** either value, **When** the client retries the upload to completion, **Then** the image
   becomes `active`.
4. **Given** either value and a Lightstack process that stops while an upload holds an image in
   `saving`, **When** a Lightstack process runs on that node — restarted, or a second one — and two
   minutes have passed, **Then** the image is `killed`; deleting it removes its partial data, and a new
   image uploads normally. An upload of a live process on the same node is never touched.

---

### User Story 5 - Image functions live at upstream's paths (Priority: P2)

An operator lists, prefetches, removes and clears cached images with `openstack cached image …` or
`glance cache-…`; a client discovers import methods and stores. Those clients call upstream's paths —
`/v2/cache…`, `/v2/info/import`, `/v2/info/stores…` — which Lightstack does not serve today, so every
one of them fails. Under both values the functions move to upstream's paths with upstream's answers,
and the Lightstack-only paths answer as upstream answers them. `POST /v2/images/{id}/stage`, a method
upstream never routed, is refused with `405`; staging works with `PUT`, as before.

**Why this priority**: No client can reach Lightstack's cache or store discovery today. The cache move
is also what makes Gazpacho's `405` for the cache `POST`s (FR-007) fall out of the routes.

**Independent Test**: Run the cache commands of the OpenStack CLI and the discovery calls against
both values; call each old path.

**Acceptance Scenarios**:

1. **Given** either value and an administrator, **When** they list the cache (`GET /v2/cache`),
   **Then** `200` with `cached_images` (`image_id`, `hits`, `last_accessed`, `last_modified`, `size`)
   and `queued_images`; a non-administrator gets `403`.
2. **Given** either value and an administrator, **When** they cache an active image
   (`PUT /v2/cache/{image_id}`), **Then** `202` and it is listed as cached; a non-active image is `400`,
   an unknown one `404`.
3. **Given** either value and an administrator, **When** they remove one entry
   (`DELETE /v2/cache/{image_id}`) or clear the cache (`DELETE /v2/cache`, with or without
   `x-image-cache-clear-target`), **Then** `204` and the entries are gone; any other target value is
   `400`.
4. **Given** either value, **When** a client reads `GET /v2/info/import`, **Then** it gets upstream's
   `import-methods` object naming the methods Lightstack accepts; **When** it reads
   `GET /v2/info/stores`, **Then** each configured store with `id` and, for the default one,
   `"default": "true"`; **When** an administrator reads `GET /v2/info/stores/detail`, **Then** each
   store with `type`, `properties` and `weight`, and a non-administrator gets `403`.
5. **Given** either value, **When** a client calls any of the seven old paths, **Then** the answer is
   upstream's for that path (Edge Cases), and nothing happens.
6. **Given** either value, **When** a client sends `POST /v2/images/{id}/stage`, **Then** `405` with
   `Allow: PUT`, and nothing is staged; `PUT` stages as today.

---

### User Story 6 - A web-download import brings the image in, safely (Priority: P1)

A user imports an image from a URL (`web-download`). Under both values Lightstack fetches it and the
image becomes `active` with the fetched data — today it becomes `active` with no data at all. The
fetch is held to upstream's rules: only `http`/`https` on ports 80 and 443, no loopback or link-local
destination, no encoded IP address, every redirect checked by the same rules, and no more than the
image size cap read — whether or not the source announces a length. `import_from` in
`POST /v2/tasks` is held to the same URI rules.

**Why this priority**: An image that is `active` without data breaks every boot from it, and a fetch
without upstream's checks reaches the cloud's own metadata and internal services (SSRF). Both values.

**Independent Test**: Import from a reachable URL, from a source larger than the cap that sends no
`Content-Length`, from a redirect to `127.0.0.1`, and from an encoded IP, under each value.

**Acceptance Scenarios**:

1. **Given** either value and a queued image with disk and container format set, **When** a user
   imports it with `web-download` from an allowed URL, **Then** `202`, and when it arrives the image
   is already `active` with the source's bytes, size and checksum.
2. **Given** either value, **When** the URI fails the rules (scheme, port, loopback, link-local or
   unspecified host such as `0.0.0.0`, encoded IP such as `2130706433` or `0x7f000001`, a name that does
   not resolve), **Then** `400`
   "URI for web-download does not pass filtering: <uri>", and the image stays `queued`.
3. **Given** either value and a source that sends more than the size cap without `Content-Length`,
   **When** the import runs, **Then** it fails once the cap is passed, the image returns to `queued`,
   and nothing of it remains stored.
4. **Given** either value and a source that redirects to a destination failing the rules, **When** the
   import runs, **Then** the redirect is not followed, the import fails, and the image returns to
   `queued`.
5. **Given** either value and a source whose length differs from its `Content-Length`, **When** the
   import runs, **Then** it fails and the image returns to `queued`.
6. **Given** either value and an image that is not `queued`, or lacks a disk or container format,
   **When** a user imports it with `web-download`, **Then** `409`, nothing changes.
7. **Given** either value, **When** `POST /v2/tasks` of type `import` names an `import_from` that is
   missing, a `file://` URI, a scheme other than `http`/`https`, or a URI failing the rules, **Then**
   `400` with upstream's message, and no task is created. `0.0.0.0` and `::` are refused the same way
  (FR-022).
8. **Given** either value and a fetch that takes longer than the server's usual response deadline,
   **When** it completes, **Then** the client still receives the `202`, with the image `active`.
9. **Given** either value and a process that stops while an import holds an image in `importing`,
   **When** its node corrects it (FR-020), **Then** the image is `killed`, and deleting it removes what
   was stored.
10. **Given** either value and a source that answers with a compressed transfer encoding the client did
    not ask for, **When** the import runs, **Then** the stored bytes and checksum are the bytes sent.
11. **Given** either value and a source that sends its headers and part of its body and then nothing
    more, **When** it has sent nothing for one second, **Then** the fetch fails: `202`, the image back
    in `queued`, nothing stored (FR-021).

---

### User Story 7 - The evidence is on record (Priority: P3)

A maintainer preparing the next release swap can see, per endpoint and per release, what was checked
and what was found — and the compatibility report states Image per release.

**Why this priority**: The next swap starts from it. No runtime behaviour.

**Independent Test**: Read this spec's per-endpoint table and the compatibility report.

**Acceptance Scenarios**:

1. **Given** this spec, **When** a maintainer looks up any endpoint of the issue's list, **Then** it
   has a result for both releases.
2. **Given** the compatibility report, **When** a reader looks up Image, **Then** it names `v2.17`
   for `previous`, `v2.18` for `actual`, and the behaviours that differ between them.

### Edge Cases

- **`prefer` with empty items** (`prefer=`, `prefer=,`, `prefer= s3 ,`): items are trimmed and empty
  ones dropped, as upstream; no item left means a download as without the parameter.
- **`prefer` naming every store, or a store twice**: the order given decides; a repeat changes
  nothing.
- **`prefer` on a single-store deployment**: Lightstack presents itself as multi-store (its version
  list includes `v2.8`–`v2.13`), so naming the one configured store is accepted and naming another is
  `400` "not configured"; upstream's "not available when multiple backends are not enabled" `400` is
  never sent.
- **`prefer` when the image is not visible**: `404`, as without `prefer`. **When it is visible but not
  `active`**: a store that is not configured is refused first (`400`), then the state (`409`) — upstream
  validates the stores right after the lookup and the download authorization, before anything reads
  the image's state or data (`image_data.py` `download`).
- **Prune with exactly the maximum cached**: nothing is pruned (upstream prunes only while over).
- **Concurrent clean or prune requests**: serialized, as upstream's lock; the second sees the first's
  result.
- **`GET /v2/cache/nodes/` without an image id**: not that route; answered as an unknown path.
- **Switching `previous` → `actual`**: no stored data differs between values; cached images, staged
  images and stores read the same.
- **Old paths after the move**, answered as upstream's router answers them: `GET /v2/cache/images`
  matches `/cache/{image_id}` → `405` `Allow: DELETE, PUT`; `DELETE /v2/cache/images` removes the
  cache entry of an image with id `images` → `404`; `PUT`/`DELETE /v2/cache/images/{id}`,
  `GET /v2/stores`, `GET /v2/stores/info` → `404`; `GET /v2/images/{id}/import` → `405` `Allow: POST`.
- **`PUT /v2/cache/{image_id}` for an image already cached**: `202`, nothing changes.
- **`web-download` to a private (RFC 1918) address**: allowed, as upstream — private clouds fetch from
  internal hosts. Loopback and link-local (the metadata address `169.254.169.254` among them) are not,
  nor `0.0.0.0` or `::` (FR-022), whether named directly, resolved from a name, or a redirect's
  target.
- **A name resolving to several addresses**: the fetch connects only to an address that passed the
  rules, so a second resolution cannot redirect it (upstream pins the address).
- **A process stops mid-upload or mid-import**: the image waits in `saving`/`importing` until its node
  corrects it to `killed` (FR-020); an upload or import meanwhile, and afterwards, answers `409`, as for
  any image not `queued`. A process that only missed liveness renewals (a paused process, a database
  outage) and then finishes finds its image `killed`: its activation fails and it answers as a failed
  write. `killed` is terminal, so no second writer can claim the image while the first is still
  writing.

## Requirements *(mandatory)*

### Functional Requirements

**Version**

- **FR-001**: `GET /` MUST list, for `previous`, the 18 Gazpacho entries and, for `actual`, the 19
  Hibiscus entries of the Context table — ids, statuses and order as upstream's for cache on and
  multiple stores on — each with its `self` link. The entries both releases share MUST be written
  once in the version table and referenced by both entries.
- **FR-002**: `GET /v2` MUST name the selected entry's `CURRENT` version (`v2.17`, `v2.18`), wherever
  it sits in the list.
- **FR-003**: Nothing but the version table MAY hold an Image version value; the Image service reads
  the entry it received at construction (SPEC-036).

**Cache API (Hibiscus, `actual` only)**

- **FR-004**: With `actual`, `POST /v2/cache/clean` MUST uncache every cached image that is not
  `active` (Lightstack's cache holds no partial entries, so upstream's "stalled" never occurs), answer
  `200` with an empty body, and be allowed to administrators only (`403` otherwise, nothing changed).
- **FR-005**: With `actual`, `POST /v2/cache/prune` MUST, while the cached images' total size exceeds
  the cache maximum, uncache the least recently cached image; it MUST answer `200` with
  `{"total_files_pruned": <count>, "total_bytes_pruned": <bytes>}` (both `0` when within the
  maximum), and be allowed to administrators only (`403` otherwise, nothing changed).
- **FR-006**: With `actual`, `GET /v2/cache/nodes/{image_id}` MUST answer `403` to a
  non-administrator and `409` "Centralized caching is not enabled" to an administrator, whether the
  image exists or not — upstream's order with a node-local cache.
- **FR-007**: With `previous`, `GET /v2/cache/nodes/{image_id}` MUST answer `404`, and
  `POST /v2/cache/clean` and `POST /v2/cache/prune` MUST answer `405` with `Allow: DELETE, PUT` — the
  `/cache/{image_id}` route Gazpacho matches them against. Nothing changes.

**Store preference on download (Hibiscus, `actual` only)**

- **FR-008**: With `actual`, `GET /v2/images/{id}/file?prefer=…` MUST read the image from the named
  stores first, in the given order, then from the remaining configured stores in their usual order;
  the bytes sent MUST be those of the image.
- **FR-009**: With `actual`, a `prefer` item naming a store that is not configured MUST be refused
  with `400` "Store '<name>' is not configured." before any data is sent. The check MUST come after
  the image lookup and the download authorization and before the image-state check, as upstream.
  Whoever may download may use `prefer` (upstream's `download_from_store` default).
- **FR-010**: With `previous`, `prefer` MUST be ignored: the answer is the one without it.

**Interrupted upload**

- **FR-011**: With `actual`, an upload (`PUT …/file`, `PUT …/stage`) whose client disconnects before
  the body is complete MUST be recorded as `400` "Client disconnected during chunked upload." With
  either value the image MUST return to `queued` and nothing partial MUST remain readable.

**Paths upstream does not have**

- **FR-012**: `POST /v2/images/{image_id}/stage` MUST answer `405` with `Allow: PUT` under both
  values, as upstream on every branch (`router.py`: the stage path routes `PUT` only).
- **FR-013**: Under both values the seven Lightstack-only paths MUST move to upstream's paths, with
  upstream's answers, and the old paths MUST answer as upstream's router answers them (Edge Cases):
  - `GET /v2/cache` → `200` `{"cached_images": [{image_id, hits, last_accessed, last_modified, size}],
    "queued_images": [<image id>…]}`; `DELETE /v2/cache` → `204`, clearing the cache, the queue or both
    per `x-image-cache-clear-target` (`cache`, `queue`, empty), any other value `400`;
    `PUT /v2/cache/{image_id}` → `202`, `404` for an unknown image, `400` for one not `active`;
    `DELETE /v2/cache/{image_id}` → `204`, `404` when the image is neither known nor cached. All four
    administrator-only (`403`), checked in upstream's order: the image lookup before the policy on the
    two per-image calls.
  - `GET /v2/info/import` → `200` `{"import-methods": {"description": "Import methods available.",
    "type": "array", "value": [<methods>]}}`, any authenticated caller.
  - `GET /v2/info/stores` → `200` `{"stores": [{"id", "description"?, "default": "true"?}]}`, any
    authenticated caller; `GET /v2/info/stores/detail` → the same plus `type`, `properties` and
    `weight` per store, administrators (and the `service` role) only, `403` otherwise.
- **FR-014**: Under both values a `web-download` import MUST fetch the source and store it as the
  image's data, ending `active` with the fetched size and checksum. It MUST answer `202`; `400`
  "URI for web-download does not pass filtering: <uri>" when the URI fails the rules; `409` when the
  image is not `queued` or lacks a disk or container format. The fetch MUST stop and fail once more
  than the image size cap is read, with or without `Content-Length`; MUST fail when the bytes read
  differ from a declared `Content-Length`; MUST validate every redirect by the same rules before
  following it; and MUST connect only to an address that passed them. A failed fetch MUST return the
  image to `queued` with nothing stored. The bytes stored MUST be the bytes the source sent: the fetch
  asks for no transfer compression and decodes none, as upstream's client. The rules are upstream's
  defaults: schemes `http`, `https`;
  ports 80, 443; a host given as an IP only in standard notation, a name only when it resolves;
  loopback and link-local destinations refused, and unspecified ones (FR-022); private ranges
  allowed.
- **FR-015**: Under both values `POST /v2/tasks` of type `import` MUST refuse with `400`, creating no
  task: a missing `import_from` ("Invalid location: …"), a `file://`/`filesystem://` URI ("File based
  imports are not allowed. …"), another scheme ("The given uri is not valid. …"), and a URI failing
  FR-014's rules ("URI for legacy import task does not pass filtering: <uri>").

**Everything else**

- **FR-016**: Every endpoint this spec records as unchanged or not applicable MUST answer exactly as
  it does today, under both values.
- **FR-017**: Where the two values differ (FR-001, FR-002, FR-004–FR-011), the behaviour MUST be
  selected by the release entry the Image service receives (SPEC-036), never by a check of the
  setting's name in a handler.

**Verification and documentation**

- **FR-018**: Unit tests and contract tests MUST cover US1–US6 for both values, and the
  existing unit, contract and quick integration suites MUST pass for both values. The contract tests
  that call the old paths move to the new ones. Four scenarios are covered by unit tests and the
  quickstart only, because a shared server cannot reproduce them: US4-4 and US6-9 (a process that
  stops), US6-8 (a fetch outlasting the server's write deadline), US6-10 (a source that compresses
  unasked).
- **FR-019**: The OpenStack compatibility report MUST state Image per value: the version lists, the
  cache endpoints, `prefer`, the interrupted-upload answer, the moved paths, `web-download`, and the
  removed stage method. `docs/UPGRADING.md` MUST name the moved paths and the refused `POST` stage.

**Interrupted data writes (both values)**

- **FR-020**: An image a process left in `saving` (upload) or `importing` (`web-download`) because the
  process stopped MUST be set to `killed`, upstream's status for an image whose data upload failed
  (not readable), with its claim cleared. A live Lightstack process on the node that made the claim
  corrects it, at its start or while it runs, no later than two minutes after the claiming process
  stopped renewing its liveness (one minute until that liveness counts as stale, then at most one
  minute until the next pass). The partial data stays until the image is deleted, which reclaims it as
  for any image. A `killed` image accepts no upload or import (`409`, it is not `queued`); deleting it
  is the way on. An image whose claiming process is still live MUST never be set to `killed`, even
  when it shares the node (a second process, a rolling update). An image a live process's request
  still writes MUST never be touched at all. An image a live process claimed whose request has ended
  — its undo's return to `queued` failed (a write lock held past the database's lock wait, an
  outage) — MUST be returned to `queued` by that process's next pass, within one minute; the undo
  itself MUST wait as long as the database's bounded lock wait before it fails. A process that had only stopped renewing its
  liveness and then finishes finds its image `killed`: its write fails, and its own undo leaves the
  image `killed`. The correction accepts no work and answers no request; uploads and imports
  themselves still finish or undo their own claim before they answer. Upstream has no correction (the
  image stays in `saving` or `importing` until an operator deletes it); this divergence is entry 8 of
  the constitution's register, required by Article II's reservation exception.

**Import answer timing (both values)**

- **FR-021**: A `web-download` import MUST answer `202` once the fetch has ended, the image `active`,
  or back in `queued` after a failed fetch, however long the fetch takes; the server MUST NOT close the
  connection before that answer because of its own response deadline. Upstream answers `202` at once
  and fetches in a background task; this divergence is entry 6 of the constitution's register
  (Article II forbids the background task). A client that stops waiting for the answer MUST NOT cancel
  the fetch: the import runs to its end, as upstream's task does whatever its client does. "However
  long" holds while the source keeps sending: a source that sends nothing for one second while its
  body is read fails the fetch (Article III), and the image is back in `queued`. Upstream's task has no
  such bound, but it holds no request and no claim while it waits.

**Unspecified addresses (both values)**

- **FR-022**: A `web-download` import and an `import` task's `import_from` MUST refuse a host that is,
  or resolves to, or redirects to an unspecified address (`0.0.0.0`, `::`, and `::ffff:0.0.0.0`), with
  the same `400` and message as any URI that fails the filter (FR-014, FR-015). Upstream's filter
  accepts them, and a connection to one reaches the local host on Linux, bypassing upstream's own
  refusal of loopback. This divergence is entry 7 of the constitution's register (the security ground
  of Article I's necessity limit).

**Import checks (both values)**

- **FR-023**: `POST /v2/images/{image_id}/import` MUST check a request in upstream's order, the same in
  both releases (`glance/api/v2/images.py`, `_validate_import_body` and `import_image`), and change
  nothing when it refuses. The body first, before the image is looked up: `400` "Import request
  requires a 'method' field.", `400` "Import request requires a 'name' field.", `400` "Unknown import
  method name '<name>'." for a method other than `glance-direct` and `web-download` (the methods
  `GET /v2/info/import` lists). Then the image: `404` unless it is the caller's; `409` "Image with
  status active cannot be target for import"; for `glance-direct` on an image not `uploading`, `409`
  "Image needs to be staged before 'glance-direct' method can be used"; for `web-download` on an image
  not `queued`, `409` "Image needs to be in 'queued' state to use 'web-download' method"; then `409`
  "'container_format' needs to be set before import" and "'disk_format' needs to be set before
  import". `glance-direct` activates the image compare-and-set on `uploading`, so a `killed` image, or
  one an upload or import is writing, is never made `active` by an import.

### Key Entities

- **Release entry (Image)**: the version list for one release — id, status, order — plus the
  per-release behaviour choices (cache maintenance and node endpoints, `prefer`, the
  interrupted-upload answer) the Image service receives at construction.
- **Cached image**: an image Lightstack records as cached, with its size and the instant it was
  cached; what clean, prune and the existing cache endpoints act on. Shared by all nodes through the
  one database.
- **Store**: one configured image backend (`local`, `rbd`, `s3`), named as `GET /v2/info/stores` names
  it; what `prefer` refers to.
- **Import source**: the URL a `web-download` import fetches, and the rules it and every redirect
  must pass.
- **Data claim**: which node and which process hold an image in `saving` or `importing`; what the
  correction of FR-020 reads, together with each process's liveness. Shared by all nodes through the
  one database, as Block Storage's create reservations already are.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: All 51 endpoints of the issue's list plus the 3 added and the 7 moved in have a recorded
  result for both releases (this spec's table) — 61 of 61.
- **SC-002**: Under each value, `GET /` matches upstream's list for cache on and multiple stores on
  entry for entry: 18 of 18 under `previous`, 19 of 19 under `actual`.
- **SC-003**: With `actual`, 100% of cache clean, prune and node requests from non-administrators are
  refused and change nothing; with `previous`, 0 of them reach a handler.
- **SC-004**: With `actual`, a download naming the fallback store reads from it first in 100% of
  attempts; with `previous`, `prefer` changes 0 answers.
- **SC-005**: Under both values, 100% of uploads and imports interrupted by their client leave the
  image `queued` and retryable; 100% of those whose process stopped end `killed` within two minutes,
  while a Lightstack process runs on that node, and deleting them reclaims their data.
- **SC-006**: Under both values, 100% of `web-download` imports from an allowed source end `active`
  with the source's bytes; 0 imports read past the size cap, follow a disallowed redirect, or connect
  to a loopback, link-local or unspecified address.
- **SC-007**: The OpenStack CLI's cache commands (`openstack cached image list|queue|delete|clear`) work
  against both values (today: 0 of them).
- **SC-008**: Unit, contract and quick integration suites pass for both values, with no test that
  passed before this feature failing after it.

## Assumptions

- The epic's rule decides scope: removed → removed, changed → changed, added (inside an implemented
  family) → added; families Lightstack does not implement are not added. A path that exists in no
  upstream release is "removed" (the precedent of SPEC-037 FR-012).
- "Changed in a release" means changed against the release before it. Differences Lightstack already
  had against Flamingo go to the epic's bug ticket. Found while checking, for that ticket:
  - `GET /` answers `200`; upstream answers `300 Multiple Choices` (and `200` at `GET /versions`,
    which Lightstack does not route);
  - Lightstack runs no format inspection or safety check on uploaded data (`disk_format` mismatch,
    GPT/MBR, …); upstream refuses such data with `415`;
  - image `PATCH` and data upload accept any `Content-Type`; upstream answers `415`;
  - `glance-direct` staging discards the bytes, so an import activates an image with no data;
  - `POST /v2/tasks` stores a task that never runs, open to every caller; upstream runs it, and its
    `tasks_api_access` defaults to administrators;
  - `GET /v2/images/{image_id}/tasks` (v2.12) is not served;
  - `DELETE /v2/stores/{store_id}/{image_id}` (v2.10) is not served;
  - `glance-direct` import does not check that the image was staged (`uploading`), nor its formats.
- Lightstack's cache is a record per image in the shared database (the instant it was cached and the
  image's size), not files on a node. Clean removes records that no longer describe a usable cached
  image (the image is gone or not `active`); Lightstack has no partial cache files, so nothing is
  ever "stalled". Prune orders by the instant cached, as the closest Lightstack has to upstream's
  last access.
- The cache maximum is upstream's default `image_cache_max_size`, 10 GiB, and is not configurable;
  a setting can follow when an operator needs one.
- Lightstack's stores are the entries of `glance.storage_mode`, in order (`local`, `s3`, `local,s3`,
  …; stub mode has one, `local`); the first is the default. Today's `GET /v2/stores` lists `local` in
  every mode, which this replaces. Its version list includes the multi-store versions, so it treats
  multiple stores as on in every storage mode (Edge Cases).
- Upstream's disconnect fix lives in the uWSGI chunked reader. Lightstack applies it to any upload
  body cut short by the client, chunked or with `Content-Length`; a disconnected client reads no
  answer either way. Under `previous` Lightstack keeps today's answer (`503`) rather than copying
  Gazpacho's `500`, which is a property of the uWSGI reader, not of the API; the image state, the
  part a client acts on, is the same.
- Images Lightstack serves are never "served from cache" in upstream's sense (the cache records no
  data), so upstream's rule that cached images bypass `prefer` never applies.
- Lightstack caches on request: `PUT /v2/cache/{image_id}` records the image as cached at once, so
  the queue is always empty and `queued_images` is `[]`. `hits` is `0`: upstream counts reads served
  from the cache, and Lightstack's cache record serves none.
- `web-download` runs within the import request, as Lightstack's operations are synchronous
  (FR-021, register entry 6). The status code, the empty body and the image's end state are
  upstream's, also when the client stops waiting (the fetch is not cancelled with the request); only
  the moment of the answer differs. The import filter is
  not configurable (upstream's defaults); a setting can follow when an operator needs one. The size cap
  is Lightstack's existing upload cap, the same one `PUT …/file` enforces.
- One database schema serves both values (epic decision). FR-020 records the data claim on the image
  (its node and process), which applies to both. The cache needs nothing new.

## Dependencies

- SPEC-036 / #673 (`api_version`, the version table, the entry each service receives) — in this
  branch's base.

## Out of Scope

- Resource families Lightstack does not implement: the locations API (`POST`/`GET
  /v2/images/{id}/locations`, locations `PATCH`), metadef objects, properties and tags beyond their
  schemas, `glance-download` and `copy-image` import, per-store deletion, `GET /v2/info/usage`.
- Endpoints upstream already had in Flamingo and Lightstack lacks, and the Flamingo-era differences
  listed under Assumptions — the epic's bug ticket.
- A centralized cache driver; per-store import status; a configurable cache maximum or import
  filter; `glance-direct` staging (bug ticket).
- The version-table mechanism (#673).

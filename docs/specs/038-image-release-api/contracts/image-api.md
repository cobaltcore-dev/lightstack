# Contract: Image API changes (SPEC-038)

All paths under the Image endpoint (`:9292`). "Both" = both `api_version` values. Error bodies use
Lightstack's existing error envelope (`common.SendError`); the messages are upstream's.

## Version discovery

### `GET /` — both

`200`. `{"versions": [{"id", "status", "links": [{"rel": "self", "href": "<base>/v2/"}]}, …]}`

| Value | `versions[].id` in order (`status` SUPPORTED unless marked) |
|---|---|
| `previous` | v2.16, v2.15, v2.14, v2.13, v2.12, v2.11, v2.10, v2.9, v2.8, **v2.17 CURRENT**, v2.7, v2.6, v2.5, v2.4, v2.3, v2.2, v2.1, v2.0 |
| `actual` | **v2.18 CURRENT**, v2.17, v2.16, v2.15, v2.14, v2.13, v2.12, v2.11, v2.10, v2.9, v2.8, v2.7, v2.6, v2.5, v2.4, v2.3, v2.2, v2.1, v2.0 |

### `GET /v2` — both

`200`. `{"version": {"id": "v2.17" | "v2.18", "status": "CURRENT", "links": [self]}}`

## Cache (both) — moved from `/v2/cache/images…`

All administrator-only.

| Request | Checks, in order | Success |
|---|---|---|
| `GET /v2/cache` | admin (`403`) | `200` `{"cached_images": [{"image_id", "hits": 0, "last_accessed": <epoch s>, "last_modified": <epoch s>, "size"}], "queued_images": []}` |
| `DELETE /v2/cache` | admin (`403`); `x-image-cache-clear-target` ∈ {``, `cache`, `queue`} case-insensitive, else `400` "If provided 'x-image-cache-clear-target' must be 'cache', 'queue' or empty string." | `204` |
| `PUT /v2/cache/{image_id}` | image visible to the caller (`404` "Image <id> not found."); admin (`403`); `active`, else `400` "Only images with status active can be targeted for queueing" | `202` |
| `DELETE /v2/cache/{image_id}` | image visible or cached, else `404` "Image <id> not found."; admin (`403`) | `204` |

## Cache maintenance — `actual` only

| Request | Checks | Success |
|---|---|---|
| `POST /v2/cache/clean` | admin (`403`) | `200`, empty body; every cached image not `active` uncached |
| `POST /v2/cache/prune` | admin (`403`) | `200` `{"total_files_pruned": n, "total_bytes_pruned": n}`; oldest-cached first while the cached total exceeds 10737418240 bytes |
| `GET /v2/cache/nodes/{image_id}` | admin (`403`) | never succeeds: `409` "Centralized caching is not enabled", whether the image exists or not |
| any other method on these three paths | — | `405`, `Allow: POST` (clean, prune) / `Allow: GET` (nodes) |

Clean, prune and clear are serialized with each other.

**`previous`**: `POST /v2/cache/clean` and `POST /v2/cache/prune` → `405`, `Allow` = {`DELETE`, `PUT`};
`GET /v2/cache/nodes/{image_id}` → `404`.

## Discovery (both) — moved from `/v2/stores…` and `GET /v2/images/{id}/import`

| Request | Who | Success |
|---|---|---|
| `GET /v2/info/import` | any authenticated caller | `200` `{"import-methods": {"description": "Import methods available.", "type": "array", "value": ["glance-direct", "web-download"]}}` |
| `GET /v2/info/stores` | any authenticated caller | `200` `{"stores": [{"id": "local", "description": "…", "default": "true"}, {"id": "s3", "description": "…"}]}` |
| `GET /v2/info/stores/detail` | `admin` or `service`, else `403` | `200` — each store as above plus `"type"`, `"properties"` (per type), `"weight": 0` |

## Old paths (both)

| Request | Answer |
|---|---|
| `GET /v2/cache/images` | `405`, `Allow` = {`DELETE`, `PUT`} |
| `DELETE /v2/cache/images` | `404` |
| `PUT /v2/cache/images/{id}`, `DELETE /v2/cache/images/{id}` | `404` |
| `GET /v2/stores`, `GET /v2/stores/info` | `404` |
| `GET /v2/images/{id}/import` | `405`, `Allow: POST` |
| `POST /v2/images/{id}/stage` | `405`, `Allow: PUT` |

## `GET /v2/images/{image_id}/file?prefer=<store>[,<store>…]`

| Value | Behaviour |
|---|---|
| `actual` | Items split on `,`, trimmed, empties dropped. Order of checks: image visible (`404`) → each item a configured store, else `400` "Store '<name>' is not configured." → `active` (`409`) → data from the named stores in order, then the rest. A store that fails after sending bytes is not followed by another. |
| `previous` | `prefer` ignored. |

## Interrupted upload — `PUT /v2/images/{id}/file`, `PUT /v2/images/{id}/stage`

| Value | Answer recorded | Image |
|---|---|---|
| `actual` | `400` "Client disconnected during chunked upload." | `queued` |
| `previous` | as today: `503` (file), `400` "Failed to read image data" (stage) | `queued` |

## `POST /v2/images/{image_id}/import` with `{"method": {"name": "web-download", "uri": "<url>"}}` — both

| Check, in order | Answer |
|---|---|
| `method.uri` missing | `400` |
| image in the caller's project | `404` |
| image `queued` | `409` "Image needs to be in 'queued' state to use 'web-download' method" |
| `container_format` set | `409` "'container_format' needs to be set before import" |
| `disk_format` set | `409` "'disk_format' needs to be set before import" |
| URI passes the filter | `400` "URI for web-download does not pass filtering: <uri>" |
| fetch, store, activate | `202`, empty body, sent once the fetch has ended, however long it takes while the source keeps sending (one second without bytes fails the fetch); the image is `active` (or back in `queued` after a failed fetch) when the answer arrives (constitution register entry 6) |

A fetch fails — image back to `queued`, nothing stored — when: more than 10 GiB is read; the body
ends before its declared `Content-Length`; a redirect target fails the filter; the source answers a
non-2xx status; connecting, the TLS handshake or the response headers take more than 1 s each; the
client disconnects.

The filter refuses, with `400` "URI for web-download does not pass filtering: <uri>": a scheme other
than `http`/`https`; a port other than 80/443; an IP not in standard notation; a name that does not
resolve; a host that is or resolves only to loopback, link-local or unspecified addresses
(`0.0.0.0`, `::`; refusing unspecified ones is constitution register entry 7). Private ranges pass.

The request asks for no compression; the stored bytes are the bytes sent.

An image left in `saving` or `importing` by a process that stopped becomes `killed` through its node's
sweep (FR-020); no request triggers it. Uploading to or importing into a `killed` image answers `409`;
deleting it answers as for any image and reclaims its data.

Other import methods: unchanged.

## `POST /v2/tasks` with `{"type": "import", "input": {"import_from": …}}` — both

| `import_from` | Answer |
|---|---|
| missing or empty | `400` "Invalid location: <value>" |
| `file:///…`, `filesystem:///…` | `400` "File based imports are not allowed. Please use a non-local source of image data." |
| other non-http(s) | `400` "The given uri is not valid. Please specify a valid uri from the following list of supported uri ['http']" |
| http(s) failing the filter | `400` "URI for legacy import task does not pass filtering: <uri>" |
| otherwise | `201` as today |

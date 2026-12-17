# Data Model: Image — API of the actual and previous OpenStack release

**One schema change**: `images.reserved_by` and `images.reserved_owner` (one migration fragment
pair, research R12). Everything else lives in code (the version table) or in columns the baseline
already has.

## Release entry — Image (`internal/apiversion`)

| Field | `previous` (2026.1 Gazpacho) | `actual` (2026.2 Hibiscus) |
|---|---|---|
| `Versions` | 18 entries, `v2.17` CURRENT at position 10 | 19 entries, `v2.18` CURRENT first |
| `CacheMaintenance` | false | true |
| `StorePreference` | false | true |
| `DisconnectIsClientError` | false | true |

Invariants (table test): each `Versions` has exactly one `CURRENT`, no duplicate id, every other
status `SUPPORTED`; the runs `v2.16`–`v2.14`, `v2.13`–`v2.8` and `v2.7`–`v2.0` are each written once
(`imageCache`, `imageMultiStore`, `imageBase`) and referenced by both entries.

## Image (`images`, existing)

Columns this feature reads or writes:

| Column | Use |
|---|---|
| `status` | `queued` → `importing` → `active` (web-download, new); `queued` → `saving` → `active` (upload, unchanged); a failed web-download goes `importing` → `queued` |
| `size_bytes`, `checksum`, `disk_format` | set on activation, as upload (`activateUploadedImage`) |
| `container_format`, `disk_format` | must be set before a web-download (`409`) |
| `cached_at` | the cache record: non-NULL = cached; also `last_accessed` and `last_modified` in epoch seconds |
| `project_id`, `visibility` | lookup scope for import (`project_id`) and the per-image cache calls (`ImageVisibleSQL`) |
| `reserved_by`, `reserved_owner` (**new**, `text`, nullable) | the data claim: the node name and the process (owner id) that hold the image in `saving` or `importing`; written by the claim, cleared by the finalise, the undo and the sweep |
| `status` value `killed` (**new use**) | upstream's failed-upload status; set only by the sweep; terminal (no claim, no upload, no import); the image can be deleted |

State transitions added:

```text
queued --(web-download claim)--> importing --(fetch + store ok)--> active
                                  importing --(any failure)-------> queued   (stored data deleted)
queued --(upload claim)--------> saving    --(store ok)----------> active
saving | importing --(claiming process stopped; its node's sweep)--> killed (data kept until delete)
```

`importing` is upstream's status name for the same window. Every transition out of `saving` or
`importing` is compare-and-set on the status and the owner, so a finalise or an undo that arrives
after the sweep matches no row and the image stays `killed`. `killed` accepts no claim, so a lapsed
writer can never race a second one.

## Reservation owner (`reservation_owners`, existing)

Unchanged table, now shared by Block Storage and Image through `internal/reservation`: one row per
live process (`owner_id`, `node_name`, `last_heartbeat`), renewed every 30 s; an owner whose heartbeat
is older than 60 s counts as stopped. Stopped owners of a node are pruned once per sweep pass, after
both services' sweeps.

## Cache record (derived)

| Upstream field | Source |
|---|---|
| `image_id` | `images.id` |
| `size` | `images.size_bytes` |
| `last_accessed`, `last_modified` | `cached_at`, read as a time and rendered as `float64` epoch seconds |
| `hits` | `0` |
| `queued_images` | always `[]` |

Clean removes the record (`cached_at = NULL`) of every image not `active`. Prune removes records in
`cached_at` order while `SUM(size_bytes)` over cached images exceeds 10 GiB (10737418240 bytes).

## Store (derived from `glance.storage_mode`)

| Mode | `Stores()` | Default |
|---|---|---|
| `stub` | `local` | `local` |
| `local` | `local` | `local` |
| `s3` | `s3` | `s3` |
| `local,s3` | `local`, `s3` | `local` |
| `local,rbd` | `local`, `rbd` | `local` |

Store id → `type` for `/v2/info/stores/detail`: `local` → `file`, `s3` → `s3`, `rbd` → `rbd`.

## Import source (request-scoped, not stored)

| Rule | Value |
|---|---|
| schemes | `http`, `https` |
| ports | 80, 443 (explicit or default) |
| host | standard-notation IP, or a name that resolves; digits-and-dots non-IPs refused |
| addresses | loopback, link-local and unspecified (`0.0.0.0`, `::`) refused (IPv4-mapped unwrapped); private allowed |
| size | at most `uploadCap` (10 GiB) bytes read; a declared `Content-Length` must match |
| redirects | each `Location` checked by the same rules; every connection pinned to an allowed address |

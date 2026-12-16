# Contract: `os-simple-tenant-usage`

**Feature**: [../spec.md](../spec.md) | **Upstream**: Nova `simple_tenant_usage.py` at `stable/2025.2`

Two routes, authorization unchanged (FR-021):

- `GET /v2.1/os-simple-tenant-usage` — index, administrators only.
- `GET /v2.1/os-simple-tenant-usage/{project_id}` — show. An administrator's project id is taken as
  given, never looked up, so a deleted project's usage stays readable and an id that never named a
  project answers `{}`, as upstream; a name resolves as in the quota APIs; anyone else may name only
  their own project (`403` otherwise).

Order of checks, as upstream's: the query schema (unknown parameters at ≥ 2.75, then `limit`'s format
at ≥ 2.40) → authorization → window → `limit`'s value → `marker`.

Window formats: `YYYY-MM-DDThh:mm:ss`, `YYYY-MM-DDThh:mm:ss.ffffff` and `YYYY-MM-DD hh:mm:ss.ffffff`,
with two-digit fields. Upstream's `strptime` also accepts one-digit fields, a lower-case `t` and any run
of whitespace; Lightstack refuses those (`400`), a deviation no client is known to reach.

## Query parameters

| Parameter | < 2.40 | 2.40 – 2.74 | ≥ 2.75 |
|---|---|---|---|
| `start`, `end` | window | window | window |
| `detailed` (index) | `1` → instance lists | same | same |
| `limit` | ignored | paging | paging |
| `marker` | ignored | paging | paging |
| anything else | ignored | ignored | `400` |

## Fixture for the examples

Window `start=2026-12-01T00:00:00&end=2026-12-01T10:00:00`. Flavor `m1.small` = 1 vCPU, 2048 MB,
20 GB. Project P owns:

| id | launched | terminated | status |
|---|---|---|---|
| a | 2026-11-30T22:00:00 | — | ACTIVE |
| b | 2026-12-01T04:00:00 | 2026-12-01T06:00:00 (deleted) | — |
| c | 2026-12-01T08:00:00 | — | SHUTOFF |
| d | never | — | ERROR |

Hours: a 10, b 2, c 2; d unlisted.

### C1 — show, one page (≥ 2.40)

`GET …/os-simple-tenant-usage/P?start=…&end=…`

```json
{"tenant_usage": {
  "tenant_id": "P",
  "start": "2026-12-01T00:00:00.000000", "stop": "2026-12-01T10:00:00.000000",
  "total_hours": 14.0,
  "total_vcpus_usage": 14.0,
  "total_memory_mb_usage": 28672.0,
  "total_local_gb_usage": 280.0,
  "server_usages": [
    {"instance_id": "a", "name": "…", "tenant_id": "P", "flavor": "m1.small",
     "vcpus": 1, "memory_mb": 2048, "local_gb": 20, "hours": 10.0,
     "started_at": "2026-11-30T22:00:00.000000", "ended_at": null,
     "state": "active", "uptime": "…"},
    {"instance_id": "b", "flavor": "m1.small", "hours": 2.0,
     "started_at": "2026-12-01T04:00:00.000000", "ended_at": "2026-12-01T06:00:00.000000",
     "state": "terminated", "uptime": 7200},
    {"instance_id": "c", "flavor": "m1.small", "hours": 2.0, "state": "stopped"}
  ]}}
```

(`uptime` for a running instance is measured to the time of the request; shown elided.) Three
instances < 1000: no link.

### C2 — show, paged (≥ 2.40)

`…&limit=2` → `server_usages` a, b; totals 12 h / 12 / 24576 / 240;
`tenant_usage_links: [{"rel": "next", "href":
"http://<host>:8774/v2.1/os-simple-tenant-usage/P?end=…&limit=2&marker=b&start=…"}]`.
`…&limit=2&marker=b` → c; no link. `…&marker=c` → `{"tenant_usage": {}}`.

### C3 — index

Projects P < Q. `GET /v2.1/os-simple-tenant-usage?start=…&end=…&detailed=1&limit=2&marker=a` →
`tenant_usages: [P(b, c)]` plus a link with `marker=c`; then `…&marker=c` → `[Q(…)]`.
Without `detailed=1`, the same entries without `server_usages`, and the same links.

### C4 — refusals

| Request | Version | Status | Message |
|---|---|---|---|
| `?marker=<uuid of nothing>` | ≥ 2.40 | `400` | `Marker <marker> could not be found.` |
| `?marker=not-a-uuid` | ≥ 2.40 | `400` | `Marker not-a-uuid could not be found.` |
| `?limit=-1` | ≥ 2.40 | `400` | `Invalid input for query parameters limit. Value: -1. '-1' does not match '^[0-9]*$'` |
| `?start=2026-12-01T00:00:00Z` | all | `400` | `Invalid datetime string: Datetime is in invalid format` |
| `?start=…T10:00:00&end=…T09:00:00` | all | `400` | `Invalid start time. The start time cannot occur after the end time.` |
| `?foo=1` | ≥ 2.75 | `400` | `Additional properties are not allowed ('foo' was unexpected)` |
| `?foo=1&bar=2` | ≥ 2.75 | `400` | `Additional properties are not allowed ('bar', 'foo' were unexpected)` |
| `?start=bad&limit=x` | ≥ 2.40 | `400` | the `limit` message: the schema is checked before the window |
| index as a non-administrator, `?limit=x` | ≥ 2.40 | `400` | the `limit` message: the schema is checked before the policy |

Compute error envelope: `{"badRequest": {"code": 400, "message": …}}`.

### C5 — accepted edge values

| Request | Result |
|---|---|
| no `start`, no `end` | window = now..now; running instances listed with ~0 hours |
| `end` in the future | `stop` = time of the request |
| `?limit=0` | show `{}` / index `[]`, no link |
| `?limit=5000` | ≤ 1000 instances; link iff exactly 1000 |
| `?marker=<deleted instance, record retained>` | page after its position |
| show P with `?marker=<instance of R>` | R < P: from P's first; R > P: `{}` |
| `?foo=1` at 2.74 | ignored |

### C6 — below 2.40

`OpenStack-API-Version: compute 2.39`, any `limit`/`marker` → every instance in the window up to
1000, in order, no `…_links`; the window, figures, `{}` and `detailed` rules apply.

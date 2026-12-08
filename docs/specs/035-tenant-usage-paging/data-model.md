# Data Model: Usage Reports — Paging and Upstream Parity

**Feature**: [spec.md](spec.md) | **Date**: 2026-12-08 (revised)

One new table. Two existing tables read.

## New: `deleted_instances` (fragment pair per backend, research R4)

| Column | PostgreSQL | SQLite | Null | Source at delete |
|---|---|---|---|---|
| `id` | `uuid` PRIMARY KEY | `TEXT` PRIMARY KEY | no | `instances.id` |
| `project_id` | `uuid` | `TEXT` | no | `instances.project_id` — **no foreign key** |
| `name` | `varchar(255)` | `TEXT CHECK (length(name) <= 255)` | no | `instances.name` |
| `flavor_name` | `varchar(255)` | `TEXT CHECK (length(flavor_name) <= 255)` | yes | `flavors.name` |
| `vcpus` | `integer` | `INTEGER` | yes | `flavors.vcpus` |
| `memory_mb` | `integer` | `INTEGER` | yes | `flavors.ram_mb` |
| `local_gb` | `integer` | `INTEGER` | yes | `flavors.disk_gb` |
| `launched_at` | `timestamp` | `TEXT` | yes | `instances.launched_at` |
| `terminated_at` | `timestamp` | `TEXT` | no | the deletion's `time.Now()` |

Indexes: `idx_deleted_instances_terminated_at (terminated_at)`;
`idx_deleted_instances_project_id (project_id, id)`.

**Written**: once per instance, in `deleteServerRecords`' transaction, before the instance row is
deleted (FR-017). A rolled-back deletion leaves no record.
**Read**: by both usage reports (the union, research R8) and by the marker lookup (R3).
**Removed**: by the state reconciler's action-history sweep, `terminated_at < now − instance_action_retention`;
never when the retention is ≤ 0 (R5). Not by a project's deletion (Q8).
**Not written**: when a project's deletion cascades its instances away (spec Out of Scope).

## Read: `instances`

| Column | Use |
|---|---|
| `project_id`, `id` | order, keyset, show's scope, marker position |
| `name` | `name` |
| `status` | `state` via the VM-state map (R10) |
| `launched_at` | window filter, `started_at`, hours, uptime |
| `flavor_id` → `flavors.name`, `vcpus`, `ram_mb`, `disk_gb` | `flavor`, figures |

## Read: `flavors`

As above. A flavor has no ephemeral disk in Lightstack, so `local_gb` = `disk_gb`.

## Request values

| Value | Source | Rule | Versions |
|---|---|---|---|
| allowed keys | query | `start`, `end`, `limit`, `marker` (+ `detailed` on index); others → `400` | refused from 2.75, ignored below |
| window | `start`, `end` | three formats, UTC; absent → now; `end` ≤ now; `start < end` | all |
| effective limit | `limit` | absent → 1000; every value digits only; the last value counts; > 1000 → 1000 | ≥ 2.40; else 1000 |
| marker position | `marker` | the last value; UUID → live, else deleted record, any project; else `400` | ≥ 2.40; else ignored |
| detailed | `detailed` | first value `== "1"` | index, all |

## Response values

| Field | Rule |
|---|---|
| `tenant_usage` | the requested project's entry over the page, or `{}` without instances |
| `tenant_usages[]` | one entry per project on the page, in project order |
| entry `total_*` | page-local; resource totals weighted by hours |
| entry `start`, `stop` | the window after lowering |
| entry `server_usages[]` | always on show; on index only with `detailed=1` |
| `tenant_usage_links` / `tenant_usages_links` | ≥ 2.40, effective limit > 0, rows == limit |

## Lifecycle of a deleted-instance record

```text
instance deleted ──(same tx)──▶ record written ──▶ reported in windows covering its run
                                                └─▶ resolvable as a marker
                    retention elapsed after terminated_at ──▶ swept
```

## User Story 7: references to `projects`

| Table | Reference to `projects` after this feature |
|---|---|
| `role_assignments`, `credentials` | `ON DELETE CASCADE` (unchanged) |
| `instances`, `server_groups`, `networks`, `subnets`, `ports`, `routers`, `floating_ips`, `port_forwardings`, `security_groups`, `subnet_pools`, `address_scopes`, `volumes`, `snapshots`, `volume_groups`, `images`, `quotas` | none: `project_id` is a plain column, kept when the project goes |
| `deleted_instances` | none (from the start) |

Lifecycle of a project's resource: created in a project → the project may be deleted, the resource keeps
its `project_id` → deleted by an administrator through its service's delete, with that delete's
teardown and records.

# Data Model: `api_version`

**Feature**: SPEC-036 | **Date**: 2026-12-14

No database change. No table, column or migration (FR-013, FR-014). Everything below is Go values in
`internal/apiversion`, compiled into the binary.

## Entities

### Microversion

| Field | Type | Rule |
|---|---|---|
| `Major` | int | ≥ 0 |
| `Minor` | int | ≥ 0; an integer, not a fraction: `2.9` < `2.21` < `2.100` |

Renders as `"<major>.<minor>"`. Moved from `internal/nova` (research R6); `AtLeast` is the only ordering.

### Version

One version a service's documents list.

| Field | Type | Rule |
|---|---|---|
| `ID` | string | non-empty (`v2.1`, `v3.14`, `v2.9`) |
| `Status` | string | non-empty (`CURRENT`, `SUPPORTED`, `stable`, … — upstream's word for that service) |
| `Min`, `Max` | Microversion | both zero, or `Min ≤ Max` |
| `Updated` | string | empty, or the timestamp the document shows |

### Network

`Version` plus `Extensions []string`: the aliases `GET /v2.0/extensions` lists, in order. Every alias has
an `Extension`.

### Extension

| Field | Type | Rule |
|---|---|---|
| `Alias` | string | unique; the key |
| `Name`, `Description`, `Updated` | string | the text upstream shows for the alias |

Written once; every entry listing the alias shares it.

### Release (an entry of the table)

| Field | Type | Today (both entries) |
|---|---|---|
| `Name` | string | `2026.2 Hibiscus` / `2026.1 Gazpacho` |
| `Identity` | Version | `v3.14`, `stable` |
| `Compute` | Version | `v2.1`, `CURRENT`, `2.1`–`2.90` |
| `Network` | Network | `v2.0`, `CURRENT`; `security-group`, `stateful-security-group`, `router`, `port-security`, `binding`, `provider`, `quotas`, `dhcp_agent_scheduler`, `quota_details` (order as `internal/neutron/network.go:370`) |
| `BlockStorage` | Version | `v3.0`, `CURRENT`, `3.0`–`3.71`, `2021-04-07T00:00:00Z` |
| `Image` | []Version | `[{v2.9, CURRENT}]` |
| `Placement` | Version | `v1.0`, `CURRENT`, `1.0`–`1.40` |

Every value above is shared by both entries (FR-007): it is written once as a package variable and
referenced by both.

### Selector

| Name | Entry |
|---|---|
| `actual` | the entry `actual` (today 2026.2 Hibiscus) |
| `previous` | the entry `previous` (today 2026.1 Gazpacho) |
| `""` | as `actual` |
| anything else | error naming `actual` and `previous` |

The entries carry the names `api_version` selects. Adopting a newer release swaps their names and
writes the new release into `actual` (FR-006).

## Who reads what

| Reader | Field | Where |
|---|---|---|
| `common.LoadConfig` | `Select` (validation only) | `internal/common/config.go` |
| `cmd/lightstack` startup | `Select`, `Name` (log line), the entry (to every constructor) | `cmd/lightstack/main.go` |
| Identity | `Identity` | `internal/keystone/handlers.go` `GetVersion`; root closure in `main.go` |
| Compute | `Compute` | `ListVersions`, `GetVersion`, `microversionMiddleware` |
| Network | `Network`, `ExtensionsOf` | `GetVersion`, `ListVersions`, `ListExtensions` |
| Block Storage | `BlockStorage` | `GetVersions`, `GetVersionV3` |
| Image | `Image` | `GetVersions`, `GetVersionV2` |
| Placement | `Placement` | `GetVersions`, `GetVersion` |
| Teardown | the entry (passed to Neutron; no document served) | `internal/teardown/teardown.go` |

## Lifecycle

Resolved once at startup from the configuration; fixed for the life of the process. Changing it is a
restart (FR-014). No state transitions.

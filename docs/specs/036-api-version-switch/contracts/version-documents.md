# Contract: version documents, headers and refusal

For **both** values of `api_version`, every response below equals what Lightstack serves before this
feature, field for field, with one exception (FR-011): Block Storage's root document advertises
`"version": "3.71"` (before: `"3.70"`), the same maximum as its `/v3` document.

Values come from the selected table entry (`internal/apiversion`); links and media types are built by
the handlers as before.

| Service | Request | Fields from the entry |
|---|---|---|
| Identity | `GET :35357/` | `versions.values[0].id`, `.status` |
| Identity | `GET :35357/v3` | `version.id`, `.status` |
| Compute | `GET :8774/` | `versions[0].id`, `.status`, `.version` (= Max), `.min_version` |
| Compute | `GET :8774/v2.1` | `version.id`, `.status`, `.version`, `.min_version`; headers `OpenStack-API-Version: compute <Max>`, `OpenStack-API-Minimum-Version: compute <Min>` |
| Compute | any `/v2.1/*` | header `OpenStack-API-Version: compute <applied>` (echo of the request, or Max when not negotiated), `OpenStack-API-Minimum-Version: compute <Min>` |
| Compute | any `/v2.1/*` with a version < Min or > Max | `406`, both headers with Min/Max, message `Version <v> is not supported by the API. Minimum is <Min> and maximum is <Max>.` |
| Network | `GET :9696/`, `GET :9696/v2.0` | `id`, `status` |
| Network | `GET :9696/v2.0/extensions` | one entry per alias in order: `alias`, `name`, `description`, `updated`, `links: []` |
| Block Storage | `GET :8776/`, `GET :8776/v3` | `id`, `status`, `version` (= Max), `min_version`, `updated` |
| Image | `GET :9292/`, `GET :9292/v2` | one element per listed version: `id`, `status` |
| Placement | `GET :8778/`, `GET :8778/v1` | `id`, `status`, `min_version`, `max_version` |

Unchanged on purpose (spec Assumptions): Identity's root link stays `http://localhost:<port>/v3`; Image
lists one version; Block Storage and Placement do not negotiate.

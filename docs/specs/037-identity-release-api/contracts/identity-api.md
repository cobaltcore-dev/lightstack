# Contract: Identity per release

The API is upstream Keystone's for the selected release. Only what this feature changes is listed.
Everything else answers as today under both values (FR-013).

## Token bodies: `audit_ids` (both values)

`POST /v3/auth/tokens` (`201`, `X-Subject-Token`) and `GET /v3/auth/tokens` (`200`):

```json
{"token": {"audit_ids": ["kWtGcG0aRPyO1yqtDIu2Hw"], "methods": ["password"], "expires_at": "…", "issued_at": "…", …}}
{"token": {"audit_ids": ["3T2dc1CGQxyJsHdDu1xkcw", "kWtGcG0aRPyO1yqtDIu2Hw"], "methods": ["password"], …}}
```

- The first body is from `password`: one id, the token's own.
- The second is from the `token` method: its own id, then its chain's root. A token rescoped from it
  carries the same root.

`POST /v3/s3tokens`, `POST /v3/ec2tokens` (`200`): the `token` object gains
`"audit_ids": ["<fresh id>"]`, different on every answer. Nothing else changes.

A token without `audit_ids` is not valid: `401` on every service. Lightstack never issues one.

## `DELETE /v3/auth/tokens`

Headers `X-Auth-Token` and `X-Subject-Token`, as today. A missing subject → `400`. An unknown, invalid,
revoked or expired subject → `404`.

| Value | Query | Revokes | Answer |
|---|---|---|---|
| `actual` | none, or `cascade` not false | the subject, and every token whose root is the subject's own id | `204` |
| `actual` | `cascade` ∈ `0 f false n no off` (any case) | the subject only | `204` |
| `previous` | any (not read) | the subject only | `204` |

Example, with A from `password`, B from A, and C from B:

| Revoked | Mode | A | B | C |
|---|---|---|---|---|
| A | cascade | refused | refused | refused |
| A | `?cascade=false` or `previous` | refused | valid | valid |
| B | cascade | valid | refused | valid |

A revoked token is refused (`401`) by every node on the first request after the `204`. Revoking one
token does not depend on the nodes' clocks; a chain revocation spares tokens issued after it, read on
each node's clock (spec Assumptions).

## `DELETE /v3/users/{user_id}/tokens`

**`actual`** (Hibiscus, policy `identity:revoke_tokens_for_user` = `admin_or_owner`):

| Caller | Target | Answer | Effect |
|---|---|---|---|
| the user | self | `204` | every token of the user issued up to the call is refused, the caller's own included |
| admin | any existing user | `204` | as above |
| admin | malformed id | `404` | none |
| admin | well-formed, no such user | `404` (`user`) | none |
| anyone else | any id, existing or not | `403` | none |
| no or invalid token | — | `401` | none |

The order is authorization, then existence. Tokens issued after the call are valid, including ones in
the same second. Other methods on the path answer `405`.

**`previous`** (Gazpacho has no such path): `404` for every method and caller, and nothing is revoked.

## `PATCH /v3/credentials/{credential_id}` (both values)

Body schema (Gazpacho `update_request_body`):

```json
{"credential": {"blob": "<string>"}}
```

The `credential` object is required, `blob` is required and a string, and `additionalProperties` is
false. Keys outside `credential` are ignored, as upstream.

The first failing rule answers, in this order (research.md R8). The `message` is upstream's first
line; upstream's appended jsonschema dump is not sent (spec FR-010).

| Body | Answer |
|---|---|
| `{"credential": {"blob": "x"}}` | `200` + the updated credential (today's shape) |
| malformed JSON, `[]`, `null`, `"x"` | `400` "Expecting to find valid JSON in request body. The server could not comply with the request since it is either malformed or otherwise incorrect. The client is assumed to be in error." |
| `{}`, or an empty body | `400` "'credential' is a required property" |
| `{"credential": "x"}` / `{"credential": null}` | `400` `Invalid input for field 'credential': "x" is not of type 'object'` / "… null is not of type 'object'" |
| `{"credential": {"blob": 1}}`, also with other keys | `400` "Invalid input for field 'credential/blob': 1 is not of type 'string'" |
| `{"credential": {"blob": "x", "project_id": "…"}}`, `{"credential": {"project_id": "…"}}` | `400` "Invalid input for field 'credential': Additional properties are not allowed ('project_id' was unexpected)" — refused keys come before a missing `blob` |
| `{"credential": {"blob": "x", "user_id": "…", "type": "ec2"}}` | `400` "Invalid input for field 'credential': Additional properties are not allowed ('type', 'user_id' were unexpected)" — every refused key, sorted |
| `{"credential": {}}` | `400` "Invalid input for field 'credential': 'blob' is a required property" |

- A mistyped value in a message is quoted as the client sent it, in JSON (`null`, `true`, `"x"`, `1e6`),
  where upstream writes Python's `repr` (`None`, `True`, `'x'`, `1000000.0`). Refused key names are
  quoted as Python quotes them: `'k'`, or `"k"` when the key holds `'` and no `"`.
- The body is checked before authorization, as upstream. After a valid body the order is unchanged:
  `404` for an unknown credential, `403` for another user's credential when the caller isn't an admin.
- No `400` writes anything.
- `openstack credential set` (python-openstackclient 10.4.0) sends `type` with `blob`, and so is
  refused with "… Additional properties are not allowed ('type' was unexpected)", under both values,
  as by upstream Gazpacho and Hibiscus (verified against a live server, T043).

## Version documents

`GET /` and `GET /v3`: Identity `v3.14`, `stable`, under both values. This is unchanged and guarded
(FR-001).

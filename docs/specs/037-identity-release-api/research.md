# Research: Identity — API of the actual and previous OpenStack release

Every decision below was checked against `openstack/keystone` `stable/2026.2` (`8310709c`) and
`stable/2026.1` (`64f18535`), and against Lightstack at `45865f1` + this branch.

## R1 — The audit chain lives in the token

**Decision**: `TokenClaims` gains `AuditIDs []string` (`json:"audit_ids"`), holding exactly what the
API renders: `[own]` for a token issued with `password`, `[own, root]` for one issued with `token`. The
root is the parent's last entry, which is its root if it has one and its own id otherwise. A new id is
16 bytes from `crypto/rand`, unpadded base64url, 22 characters. This is upstream's
`random_urlsafe_str()` (`token/provider.py` `issue_token`: `token.audit_id = random_urlsafe_str()`).
`AuthResponse` and `BuildTokenResponse` render the claim as `audit_ids`.

`ValidateTokenContext` refuses a token with no audit id (`401 invalid token`), as it refuses one without
an expiry. Nothing Lightstack issues lacks one (FR-002), and there is no older deployment to carry over
(Clarifications). The 13 test sites that sign `TokenClaims` by hand get the claim from one helper.

**Rationale**: upstream's model (`token_model.py` `audit_ids`). Storing the rendered list avoids a
second representation. Refusing a token without an audit id keeps revocation complete: such a token
could not be revoked at all.

**Alternatives considered**: two claims (`own`, `root`), rejected because the renderer would rebuild the
list. Deriving the id from the token's hash, rejected because no old tokens exist and a hash-derived
id cannot be known before signing.

## R2 — The exact issue instant

**Decision**: `TokenClaims` gains `IssuedAtMicros int64` (`json:"iat_us"`), the issue instant in
microseconds. Revocation compares it. `iat`, `exp` and the rendered `issued_at`/`expires_at` stay
whole seconds, as today.

**Rationale**: a user-wide revocation covers tokens issued up to the call and no later, "also when both
fall in the same second" (Edge Cases). Today `now` is truncated to the second, because a JWT
`NumericDate` carries whole seconds and the issue and validation bodies must render byte-identical
timestamps (`auth.go:376`, `:580`). Upstream compares microsecond `issued_at` against the event's
`issued_before` (`revoke/backends/sql.py` `_list_token_events`).

**Alternatives considered**:
- Setting `jwt.TimePrecision = time.Microsecond` would make `iat` exact, but it is a mutable
  package-level variable of a library. It would change every JWT the process signs, Network's node
  tokens included, and it holds only where something sets it first. Rejected.
- A one-second cut-off that refuses the whole second would refuse tokens issued after the call.
  Rejected.
- Sleeping to the next second before answering adds up to 1 s per call. Rejected.

## R3 — One revocation-event table replaces `token_revocations`

**Decision**: replace `token_revocations (token_hash, expires_at_unix)` with
`token_revocation_events`, modelled on upstream's `revocation_event`. Each row sets exactly one key:

| Kind | Key set | Written by | Matches a token when |
|---|---|---|---|
| token | `audit_id` = the token's own id | every `DELETE /v3/auth/tokens`, both values | own id equal |
| chain | `audit_chain_id` = the revoked token's own id | `DELETE /v3/auth/tokens` with `actual` and cascade | the token's root equal |
| user | `user_id` | `DELETE /v3/users/{id}/tokens` (`actual`) | user equal |

Each row also carries `issued_before_us` (the revocation instant) and `expires_at_unix`. A token is
revoked when some unexpired row matches it: a token row by the audit id alone, a chain or user row
only when `token.iat_us <= issued_before_us`. Validation runs one query:

```sql
SELECT EXISTS (
  SELECT 1 FROM token_revocation_events
  WHERE expires_at_unix > $1
    AND (audit_id = $3
         OR ((audit_chain_id = $4 OR user_id = $5) AND issued_before_us >= $2)))
```

The parameters are now, the token's `iat_us`, its own id, its root (its own id for a root token) and
its user.

Revoking a token in the middle of a chain writes `audit_chain_id` = its own id, and no other token has
that as its root. So the row matches nothing beyond the token itself, which the token row already
covers. This is upstream's comment in `revoke_token`: "for middle-of-chain tokens this is a no-op".

Revoking a root token writes a chain row that also matches the root itself, because a root's root is
its own id. That is harmless: the root is revoked either way. Upstream keys the root's chain on
`parent_audit_id`, which is null for a root. Lightstack's root-is-own-id costs one equality and keeps
the query a single OR.

**Why a token row ignores the instant.** `iat_us` comes from the clock of the node that issued the
token, and `issued_before_us` from the clock of the node that revoked it. If the issuing node runs δ
ahead, a token revoked less than δ after its issue would carry `iat_us > issued_before_us`. An
instant check would then let it stay valid until it expires, which the token-hash table never did
(SPEC-031). The audit id is unique, so a token row cannot cover anything issued later, and the
instant adds nothing. Upstream checks the instant for every event and has this race. Lightstack drops
the check only where the answer cannot differ from upstream's except under skew. Chain and user rows
keep it, since it is what spares tokens issued after the revocation. Their skew window is recorded as
an assumption (spec Assumptions, synchronised clocks), as upstream.

**Rationale**: one mechanism for the three kinds, as upstream. The token's own id is unique, so the
token row covers what `token_hash` covered. Nothing is deployed, so the table is replaced, not
migrated. The match is upstream's: `issued_before >= issued_at` for every event, so a chain or user
event covers only tokens issued up to the revocation.

**Alternatives considered**:
- Keeping `token_revocations` and adding a second table: two lookups per request on the hot path, and
  two retention paths. Rejected.
- A `users.tokens_revoked_before` column: no pruning needed, but a second mechanism, and a join from
  every validation. Rejected.
- Dropping `issued_before` from chain rows, so a token derived in a race with the revocation is still
  refused: that would be stricter than upstream, a divergence with no client asking for it. Rejected;
  upstream has the same race.

## R4 — How long a revocation is kept

**Decision**: every row is written with `expires_at_unix = revoked_at + token_ttl + 1800 s`. Expired
rows are pruned whenever a revocation is written, as today, and nothing else changes.

**Rationale**: every token a row covers was issued no later than `revoked_at`, so it expires no later
than `revoked_at + token_ttl` (FR-006). The 1800 s is upstream's `[revoke] expiration_buffer` default,
and upstream prunes events once they are older than token expiration plus that buffer
(`revoked_before_cutoff_time`). Lowering `token_ttl` between issue and revocation can shorten coverage
of tokens issued under the longer value. That is upstream's behaviour too, and the buffer absorbs
small changes.

**Alternatives considered**: the token's own `exp` for token rows, with the formula only for chain and
user rows. That gives two rules for one column with no benefit. Rejected.

## R5 — Per-release behaviour in the version table

**Decision**: `apiversion.Release.Identity` becomes `apiversion.Identity`:

```go
type Identity struct {
    Version
    CascadeRevocation bool // DELETE /v3/auth/tokens revokes the chain (Hibiscus)
    UserTokens        bool // DELETE /v3/users/{user_id}/tokens exists (Hibiscus)
}
```

The shared `identity` version stays one variable. `actual` sets both flags, `previous` neither.
`Identity.ID` and `.Status` still resolve through the embedding, so `GetVersion` and the root closure
in `main.go` don't change. `apiversion_test.go` reads `r.Identity.Version` where it builds a
`map[string]Version`.

**Rationale**: FR-014 requires the choice to come from the entry the service receives. SPEC-036 left
room for per-release fields ("every field that can differ between releases"), and `Network` already
embeds `Version` the same way.

**Alternatives considered**:
- `svc.release.Name == …` in handlers: FR-014 forbids it, and the next release swap would break it.
  Rejected.
- A keystone-local map keyed by release name: a second table. Rejected.

## R6 — `?cascade`

**Decision**: under `actual`, the request's `cascade` value is lower-cased and trimmed. `0`, `f`,
`false`, `n`, `no` and `off` select the one token, and every other value, empty or absent, cascades.
Under `previous` the parameter is not read.

**Rationale**: upstream calls `strutils.bool_from_string(args.get('cascade', 'true'), default=True)`
(`api/auth.py:351`). Its `FALSE_STRINGS` are `('0', 'f', 'false', 'off', 'n', 'no')`, and with
`default=True` any unrecognised value is true.

## R7 — `DELETE /v3/users/{user_id}/tokens`

**Decision**: the route is registered on `mgmt` only when `svc.release.Identity.UserTokens` is set. A
`previous` router therefore answers `404` through `NoRoute`, and an `actual` router answers `405` to
any other method through `NoMethod`. The handler's order is upstream's:
1. `denyIfNotSelfOrAdmin`: `403`, then `404` for a malformed id.
2. The user's row: `404 user`.
3. One user event, written with the instant the handler reads.
4. `204`.

The caller's own token is covered when the caller names themselves.

**Rationale**: upstream `UserTokensResource.delete` enforces `identity:revoke_tokens_for_user`
(`admin_or_owner`), then `get_user`, then `revoke_by_user`. When the target user is missing, the
enforcement target is built empty, so a non-owner gets `403` (Clarifications). `denyIfNotSelfOrAdmin`
is already Lightstack's self-or-admin guard for user sub-resources. Its `403` message names "EC2
credentials"; that message is pre-existing and also wrong for application credentials, so this
feature gives the guard a neutral message ("cannot manage another user's resources") rather than
adding a third caller to a wrong text.

## R8 — `PATCH /v3/credentials/{id}`

**Decision**: the body is checked before authorization, as upstream's `@request_body_schema` decorator
runs before `enforce_call`. The first failing rule answers `400`, in this order.

Rule 1 is keystone's `json_body_before_request` (`server/flask/request_processing/json_body.py`), which
runs before the view. Rules 2–6 are the schema. Keystone's `SchemaValidator.validate` raises the first
error `iter_errors` yields, not jsonschema's "best match", and `iter_errors` walks the schema's keywords
in the order the dict is written: `properties`, then `additionalProperties`, then `required`.
Observed by running upstream's `update_request_body`, key order kept, through jsonschema 4.26.0's
`Draft202012Validator` (keystone's `validator_org`) with the instance method `validate`, as keystone
calls it.

| # | Body | Message |
|---|---|---|
| 1 | not empty, and malformed JSON or not a JSON object (`[]`, `null`, `"x"`) | `Expecting to find valid JSON in request body. The server could not comply with the request since it is either malformed or otherwise incorrect. The client is assumed to be in error.` |
| 2 | no `credential` (an empty body counts as `{}`: `request_body_json` is `get_json(...) or {}`) | `'credential' is a required property` |
| 3 | `credential` not an object | `Invalid input for field 'credential': <value> is not of type 'object'` |
| 4 | `blob` present, not a string | `Invalid input for field 'credential/blob': <value> is not of type 'string'` |
| 5 | any other key | `Invalid input for field 'credential': Additional properties are not allowed ('<k1>', '<k2>' were unexpected)` (one key: `('<k>' was unexpected)`) |
| 6 | `blob` missing | `Invalid input for field 'credential': 'blob' is a required property` |

- Rule 4 wins over rule 5: `{"blob": 1, "project_id": "p"}` answers the type error.
- Rule 5 wins over rule 6: `{"type": "t"}` answers "Additional properties are not allowed ('type'
  was unexpected)"; only `{}` answers "'blob' is a required property".
- Rule 5 names every refused key, sorted.
- Rule 2 has no field prefix, because the error's path is empty (`validators.py` writes the prefix
  only `if ex.path`). Rule 1's message is keystone's `ValidationError(attribute='valid JSON',
  target='request body')`, whole.
- Upstream writes `<value>` as Python's `repr` writes the decoded JSON (`None`, `True`, `'x'`, `1.0`,
  `{'k': v}`). Lightstack writes it as the client sent it, in JSON (`null`, `true`, `"x"`, `1e6`,
  `{"k":v}`). Reproducing `repr` took an emulation of Python's numbers and strings that still
  differed from CPython on a lone surrogate (`"\ud800"`) and on a repeated key, which `encoding/json`
  cannot preserve. No client reads the value (review 2026-12-16).
- Key names in rule 5 keep Python's quoting: `'k'`, or `"k"` when the key holds `'` and no `"`, with
  Python's escapes for characters that do not print.
- Out of scope, Flamingo-era, for the bug ticket: upstream refuses a body sent with a `Content-Type`
  other than JSON ("Expecting to find application/json in Content-Type header…") on every Identity
  endpoint.

Upstream's detail is `str(ex)`. That is the line above followed by jsonschema's "Failed validating …
in schema …" and the instance dump, which includes the `blob` value. Lightstack answers the first line
only (spec FR-010).

Then the existing `credentialOwnerOrViewer` runs (`404`, `403`), and then the update.

**Rationale**: Gazpacho's `update_request_body` (`credential/schema.py:134`), keystone's validator
(`common/validation/validators.py`, identical in all three releases), and jsonschema's messages. Today's
handler ignores every key but `blob`. `python-openstackclient` 10.4.0's `credential set` sends `type`
with `blob` (verified against a live server), so it is refused under both values, as against upstream
(spec Assumptions).

**Out of scope** (Flamingo-era, listed for the bug ticket in the spec): upstream also validates an `ec2`
credential's `blob` JSON (`_validate_blob_update_keys`).

## R9 — `audit_ids` in the `/v3/s3tokens` and `/v3/ec2tokens` bodies

**Decision**: `validateSignedRequest` adds `"audit_ids": [newAuditID()]` to its `token` object. No
event is written and nothing is stored: the body is still not a token anything validates or revokes.

**Rationale**: upstream `EC2_S3_Resource` calls `issue_token`, which assigns a fresh random audit id and
no parent (FR-003a, Clarifications).

## R10 — Tests

**Decision**:
- **Unit** (`internal/keystone`), RED first: each per-release behaviour runs against both entries,
  `apiversiontest.Actual()` and `apiversion.Select("previous")`.
  - `token_audit_test.go`: the claim and its rendering, the chain root over three generations, and
    refusal of a token without an audit id.
  - `token_revocation_test.go`: cascade, `?cascade` values, middle of chain, the `previous`
    behaviour, a chain issued under `previous` and revoked under `actual`, same-second user
    revocation via `iat_us`, a token whose `iat_us` is ahead of the revoking node's clock (refused
    by its token row), retention, and two `AuthService`+`Service` instances over one pool standing
    in for two nodes.
  - `user_tokens_test.go`: `204`, `403` before `404`, `404`, the `previous` router's `404`, `405`
    for `GET` (the test engine sets `HandleMethodNotAllowed = true`, as `cmd/lightstack/main.go`
    does).
  - `credential_update_test.go`: every refusal, nothing written, `400` before `403`.
  - `s3tokens` body test: one fresh entry per answer.
- **Contract** (`test/contract/keystone/`): `token_revocation_test.go`, `user_tokens_test.go`, and
  additions to `credentials_test.go`. They branch on `LIGHTSTACK_API_VERSION` the way
  `test/contract/version_table_test.go` reads it; CI runs each contract job once per value (SPEC-036).
- **Existing tests**: 13 hand-built `TokenClaims` (7 in `auth_rgw_compat_test.go`, 3 in
  `project_domain_test.go`, 1 each in `identity_conformance_test.go`, `delete_project_test.go` and
  `internal/middleware/auth_test.go`). They are signed in 3 places:
  - `mintTestToken` (`auth_rgw_compat_test.go:572`), which the keystone sites already use;
  - a signer of its own in `identity_conformance_test.go`;
  - `mintToken` in `internal/middleware/auth_test.go`.

  `mintTestToken` gains defaults for `AuditIDs` and `IssuedAtMicros`. The conformance test's signer
  moves onto it, and the middleware's `mintToken` sets both fields itself, being in another package.
  No new helper. `TestTokenRevokeUnknownToken` keeps its assertions.
- **Approval**: after each phase's RED tests are written and seen failing, the test strategy is
  reviewed with the user before the implementation starts (constitution, Test-First Development,
  step 2).

**Rationale**: unit tests use the `actual` entry by default (`release_test.go`), so a `previous` check
has to build the entry itself. The two-instance unit test covers "every node" without a second process.

## R11 — Documentation and governance

**Decision**:
- `docs/compatibility/OPENSTACK_COMPATIBILITY_REPORT.md`, Identity section: `v3.14` for both values,
  the cascade, the user-token endpoint, the credential-update rule and `audit_ids`.
- `docs/UPGRADING.md` gets two entries:
  - under `actual`, revoking a token now also ends the tokens derived from it, and `?cascade=false`
    keeps the old behaviour;
  - credential PATCH refuses anything but `blob`.
- `CLAUDE.md`'s JWT paragraph: revocation is by audit id, chain and user, in one table.
- No constitution amendment, and no divergence-register entry: every behaviour is upstream's.

## No open questions

Technical Context has no `NEEDS CLARIFICATION`.

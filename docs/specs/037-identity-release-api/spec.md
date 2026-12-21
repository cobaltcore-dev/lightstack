# Feature Specification: Identity — API of the actual and previous OpenStack release

**Feature Branch**: `feature/674`
**Created**: 2026-12-15
**Status**: Draft
**Input**: GitHub issue cobaltcore-dev/cloud-storage#674, "[FEAT] - lightstack - Identity: API of the
actual and previous OpenStack release" (part of epic #672, depends on #673 / SPEC-036)

## Context

SPEC-036 gave Lightstack one setting, `api_version`, that picks the OpenStack release the APIs
present, and one version table every service reads. Both entries start at today's values. This
feature brings Identity to the API of both releases and records the evidence.

| `api_version` | OpenStack release | Identity API version |
|---|---|---|
| `actual` | 2026.2 Hibiscus | `v3.14` |
| `previous` | 2026.1 Gazpacho | `v3.14` |

Both releases advertise `v3.14` (`keystone/api/discovery.py`, identical on `stable/2025.2`,
`stable/2026.1` and `stable/2026.2`). The table already holds that value once, shared by both
entries. Nothing to raise.

### How each endpoint was checked

Source, not release notes. `openstack/keystone` was cloned at three branches and diffed pairwise:

| Branch | Commit |
|---|---|
| `stable/2025.2` (Flamingo, baseline) | `3f56f58802e3c94011bfd8540ab27cd959da7b32` |
| `stable/2026.1` (Gazpacho) | `64f1853547d2a45b1fc44d2bd8e1cf3bfbd7f42a` |
| `stable/2026.2` (Hibiscus) | `8310709ce8cd7c325cf3cfcc7bbcfceba4a399f0` |

Flamingo → Gazpacho is the change `previous` must carry; Gazpacho → Hibiscus is what `actual` adds on
top. A difference Lightstack already had against Flamingo is an existing gap, not a release change,
and goes to the epic's separate bug ticket.

Every non-test file that differs was read. Outside the API surface the differences are internal
(removed dead backend methods, cache invalidations, a database index, LDAP and federation fixes,
JWS signing options, locale files). The API-visible ones:

| Release | Upstream change | Source | Applies to Lightstack |
|---|---|---|---|
| Gazpacho | `PATCH /v3/credentials/{id}` accepts `blob` only, and requires it; anything else → `400` (bug 2159643) | `credential/schema.py` `update_request_body` | **Yes** — both values |
| Gazpacho | Delegated tokens (trust, application credential, OAuth1, EC2) refused on `/v3/credentials` and `OS-EC2` (bug 2159643) | `api/credentials.py` `_require_primary_auth`, `api/users.py` | No — Lightstack authenticates only `password` and `token`; it issues no delegated token |
| Gazpacho | EC2-derived tokens refused for every Identity call but validation (`ban_ec2credential_tokens`) | `auth_context.py` | No — Lightstack's `/v3/ec2tokens` and `/v3/s3tokens` issue no token |
| Gazpacho | `GET /v3/limits` policy; IdP `remote_ids` length | `api/limits.py`, `federation/schema.py` | No — family not implemented |
| Hibiscus | `DELETE /v3/auth/tokens` revokes the token **and** every token rooted at it; `?cascade=false` revokes the one token (bug 2152573) | `api/auth.py`, `token/provider.py` `revoke_token` | **Yes** — `actual` |
| Hibiscus | New `DELETE /v3/users/{user_id}/tokens`: revoke every token of a user; self or admin (bug 2152573) | `api/users.py` `UserTokensResource`, `policies/user.py` `revoke_tokens_for_user` | **Yes** — `actual` |
| Hibiscus | Durable revocation when an external read-only backend disables a user | `token/provider.py` | No — Lightstack has no external identity backend |
| Hibiscus | `ec2credential` becomes a registered marker method; `/v3/ec2tokens`, `/v3/s3tokens` answer `503` while it is disabled; the ban becomes unconditional (bug 2153453) | `api/_shared/EC2_S3_Resource.py`, `auth/plugins/ec2credential.py` | No — no token is issued there, and Lightstack has no auth-method configuration |
| Hibiscus | Paged sub-resource `next` link fixes (bugs 2134925, 2134871); LDAP marker paging | `server/flask/common.py` | No — Lightstack's Identity lists are not paged |
| Hibiscus | Access rules scoped to the owning user; trust-token expiry cap | `api/users.py`, `token/provider.py` | No — families not implemented |

No JSON schema outside credentials, federation and trusts changed. No policy default changed except
the one added for `revoke_tokens_for_user`.

### Per-endpoint result

Result per release, relative to the release before it. "Unchanged" means the upstream source for
the path, method, parameters, bodies, status codes and policy is identical.

| Endpoint | Gazpacho (`previous`) | Hibiscus (`actual`) |
|---|---|---|
| `GET /` | unchanged | unchanged |
| `GET /v3` | unchanged | unchanged |
| `POST /v3/auth/tokens` | unchanged | unchanged¹ |
| `GET /v3/auth/tokens` | unchanged² | unchanged² |
| `DELETE /v3/auth/tokens` | unchanged | **changed** — cascade, `?cascade=false` |
| `GET /v3/auth/projects` | unchanged | unchanged |
| `POST /v3/ec2tokens` | unchanged²; `audit_ids` added (FR-003a)⁶ | changed upstream, not applicable³ |
| `POST /v3/s3tokens` | unchanged²; `audit_ids` added (FR-003a)⁶ | changed upstream, not applicable³ |
| `GET /v3/users` | unchanged | unchanged |
| `POST /v3/users` | unchanged | unchanged |
| `GET /v3/users/{user_id}` | unchanged | unchanged |
| `PATCH /v3/users/{user_id}` | unchanged | unchanged |
| `DELETE /v3/users/{user_id}` | unchanged | unchanged |
| `POST /v3/users/{user_id}/password` | unchanged | unchanged |
| `GET /v3/users/{user_id}/projects` | unchanged | unchanged⁴ |
| `GET /v3/users/{user_id}/groups` | unchanged | unchanged⁴ |
| `DELETE /v3/users/{user_id}/tokens` | — (absent) | **added** |
| `POST /v3/users/{user_id}/application_credentials` | unchanged | unchanged |
| `GET /v3/users/{user_id}/application_credentials` | unchanged | unchanged |
| `GET /v3/users/{user_id}/application_credentials/{id}` | unchanged | unchanged |
| `DELETE /v3/users/{user_id}/application_credentials/{id}` | unchanged | unchanged |
| `GET /v3/application_credentials/{id}` | **removed** — absent upstream (also in Flamingo), FR-012 | **removed** — FR-012 |
| `POST /v3/users/{user_id}/credentials/OS-EC2` | changed upstream, not applicable⁵ | unchanged |
| `GET /v3/users/{user_id}/credentials/OS-EC2` | changed upstream, not applicable⁵ | unchanged |
| `GET /v3/users/{user_id}/credentials/OS-EC2/{id}` | changed upstream, not applicable⁵ | unchanged |
| `DELETE /v3/users/{user_id}/credentials/OS-EC2/{id}` | changed upstream, not applicable⁵ | unchanged |
| `GET /v3/credentials` | changed upstream, not applicable⁵ | unchanged |
| `POST /v3/credentials` | changed upstream, not applicable⁵ | unchanged |
| `GET /v3/credentials/{id}` | changed upstream, not applicable⁵ | unchanged |
| `PATCH /v3/credentials/{id}` | **changed** — `blob` only | unchanged |
| `DELETE /v3/credentials/{id}` | changed upstream, not applicable⁵ | unchanged |
| `GET /v3/projects` | unchanged | unchanged |
| `POST /v3/projects` | unchanged | unchanged |
| `GET /v3/projects/{project_id}` | unchanged | unchanged |
| `PATCH /v3/projects/{project_id}` | unchanged | unchanged |
| `DELETE /v3/projects/{project_id}` | unchanged | unchanged |
| `GET /v3/projects/{p}/users/{u}/roles` | unchanged | unchanged |
| `GET /v3/projects/{p}/users/{u}/roles/{r}` | unchanged | unchanged |
| `PUT /v3/projects/{p}/users/{u}/roles/{r}` | unchanged | unchanged |
| `DELETE /v3/projects/{p}/users/{u}/roles/{r}` | unchanged | unchanged |
| `GET /v3/role_assignments` | unchanged | unchanged |
| `GET /v3/groups` | unchanged | unchanged |
| `POST /v3/groups` | unchanged | unchanged |
| `GET /v3/groups/{group_id}` | unchanged | unchanged |
| `PATCH /v3/groups/{group_id}` | unchanged | unchanged |
| `DELETE /v3/groups/{group_id}` | unchanged | unchanged |
| `GET /v3/groups/{group_id}/users` | unchanged | unchanged |
| `PUT /v3/groups/{group_id}/users/{user_id}` | unchanged | unchanged |
| `DELETE /v3/groups/{group_id}/users/{user_id}` | unchanged | unchanged |
| `GET /v3/roles` | unchanged | unchanged |
| `POST /v3/roles` | unchanged | unchanged |
| `GET /v3/roles/{role_id}` | unchanged | unchanged |
| `PATCH /v3/roles/{role_id}` | unchanged | unchanged |
| `DELETE /v3/roles/{role_id}` | unchanged | unchanged |
| `GET /v3/domains` | unchanged | unchanged |
| `POST /v3/domains` | unchanged | unchanged |
| `GET /v3/domains/{domain_id}` | unchanged | unchanged |
| `PATCH /v3/domains/{domain_id}` | unchanged | unchanged |
| `DELETE /v3/domains/{domain_id}` | unchanged | unchanged |
| `GET /v3/domains/{domain_id}/config` | unchanged | unchanged |
| `GET /v3/services` | unchanged | unchanged |
| `POST /v3/services` | unchanged | unchanged |
| `GET /v3/services/{service_id}` | unchanged | unchanged |
| `PATCH /v3/services/{service_id}` | unchanged | unchanged |
| `DELETE /v3/services/{service_id}` | unchanged | unchanged |
| `GET /v3/endpoints` | unchanged | unchanged |
| `POST /v3/endpoints` | unchanged | unchanged |
| `DELETE /v3/endpoints/{endpoint_id}` | unchanged | unchanged |

1. Upstream registers `ec2credential` as a method that cannot authenticate (`401`). An unregistered
   method was already `401` in Gazpacho, so the answer to a client does not change.
2. Gazpacho's opt-out `ban_ec2credential_tokens` refuses EC2-derived tokens; Lightstack mints none.
3. The `503` is tied to an auth-method configuration Lightstack does not have, and the marker to a
   token Lightstack does not mint.
4. The paged-`next`-link fix; Lightstack's lists are not paged.
5. Delegated tokens refused outright. Lightstack issues only password- and token-method tokens, so
   no request reaches the refused state. Nothing to change; recorded so a later delegation feature
   picks it up.
6. Not a release change: upstream's body carries `audit_ids` in all three releases, Lightstack's
   carries none. Brought in with the audit chain (Clarifications), for both values.

The 67 endpoints of the issue's list plus the one added: **2 changed, 1 added, 1 removed (FR-012), the
rest unchanged or not applicable**.

## Clarifications

### Session 2026-12-15

- Q: What do `audit_ids` and revocation do for a token issued before this feature that is still valid
  afterwards? → A: No such token exists — Lightstack is not deployed yet. Every token carries an audit
  id (FR-002); no token without one is handled.
- Q: Do the `token` bodies of `/v3/s3tokens` and `/v3/ec2tokens` carry `audit_ids` (upstream's do, in
  all three releases)? → A: Yes, in scope for both values: a fresh audit id, `audit_ids: [own]`, as
  upstream (FR-003a).
- Q: A non-administrator calls `DELETE /v3/users/{user_id}/tokens` for a user that does not exist —
  `403` or `404`? → A: `403`. Authorization is checked before existence, as upstream
  (`UserTokensResource.delete`); only the user themselves or an administrator can get `404` (FR-008).

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Revoking a token ends what was derived from it (Priority: P1)

A user whose token leaked revokes it. With `actual`, as in Hibiscus, every token obtained from it by
re-authenticating with the `token` method — directly or in a chain — stops working too. Otherwise the
holder of a stolen token keeps access by rescoping before the user revokes it. With `previous`, as in
Gazpacho, only the one token is revoked.

**Why this priority**: The only security change in the two releases that reaches Lightstack. It is
also the change with the most behaviour behind it.

**Independent Test**: Issue A by password, B from A, C from B. Revoke A. Validate all three on two
nodes, under both values, with and without `?cascade=false`.

**Acceptance Scenarios**:

1. **Given** `actual` and tokens A (password), B (from A), C (from B), **When** A is revoked,
   **Then** A, B and C are all refused, by every node, as soon as the call returns.
2. **Given** `actual` and the same chain, **When** A is revoked with `?cascade=false`, **Then** A is
   refused and B and C stay valid.
3. **Given** `actual` and the same chain, **When** B is revoked, **Then** B is refused and A and C
   stay valid (C's chain is rooted at A, not B — as upstream).
4. **Given** `previous` and the same chain, **When** A is revoked, with or without `?cascade`,
   **Then** A is refused and B and C stay valid.
5. **Given** either value, **When** a token is issued, **Then** its body carries `audit_ids`: one
   entry for a password token, two for a token from the `token` method — its own, then its chain's
   root.
6. **Given** either value, **When** `/v3/s3tokens` or `/v3/ec2tokens` accepts a signed request,
   **Then** the `token` body carries `audit_ids` with one entry, different on every answer.

---

### User Story 2 - A credential's type, owner and project cannot be rewritten (Priority: P1)

A client patches a credential. Both releases accept only the secret (`blob`). A request that also
names `type`, `user_id`, `project_id` or anything else is refused with `400` naming the field, and
nothing changes. Today Lightstack updates `blob` and drops the rest without a word, so the client
believes it moved the credential to another project.

**Why this priority**: Applies to both values. A silent partial update is the worse answer.

**Independent Test**: `PATCH /v3/credentials/{id}` with `blob` plus `project_id`, under each value;
read the credential back.

**Acceptance Scenarios**:

1. **Given** either value, **When** a client sends `{"credential": {"blob": "…", "project_id": "…"}}`,
   **Then** the answer is `400` naming `project_id`, and the credential reads back unchanged.
2. **Given** either value, **When** the body names `type`, `user_id`, `id` or an unknown key next to
   `blob`, **Then** `400` naming that key, nothing changed.
3. **Given** either value, **When** the body is `{"credential": {}}` or `blob` is not a string,
   **Then** `400`, nothing changed.
4. **Given** either value, **When** the body is `{"credential": {"blob": "…"}}`, **Then** `200` with
   the updated credential, as today.

---

### User Story 3 - A user ends all their sessions (Priority: P2)

With `actual`, a user — or an administrator on their behalf — revokes every token the user holds in
one call, `DELETE /v3/users/{user_id}/tokens`, as Hibiscus added. With `previous` the path does not
exist, as in Gazpacho.

**Why this priority**: New endpoint inside a family Lightstack implements, so the epic's rule adds
it. Less urgent than US1: the leaked-token case is the common one. It is, though, the only way a
Lightstack user can end every session — a password change revokes nothing today (Assumptions).

**Independent Test**: Issue two tokens for a user, call the endpoint, validate both and a token
issued afterwards; repeat as another non-admin user and under `previous`.

**Acceptance Scenarios**:

1. **Given** `actual` and a user holding two tokens, **When** the user calls it for themselves,
   **Then** `204`, and both tokens are refused by every node as soon as the call returns.
2. **Given** `actual`, **When** an administrator calls it for another user, **Then** `204` and that
   user's tokens are refused.
3. **Given** `actual`, **When** a non-administrator calls it for another user, **Then** `403` and
   nothing is revoked.
4. **Given** `actual`, **When** an administrator names a user that does not exist, **Then** `404`;
   **When** a non-administrator does, **Then** `403`.
5. **Given** `actual` and a completed revocation, **When** the user authenticates again, **Then**
   the new token is valid.
6. **Given** `previous`, **When** any caller sends the request, **Then** it is answered as a path
   the release does not have (`404`), and nothing is revoked.

---

### User Story 4 - Both values advertise the right Identity version (Priority: P2)

A client discovering Identity reads `v3.14` under either value — from `GET /` and from `GET /v3`.

**Why this priority**: Already true after SPEC-036. Kept as a guarded criterion so it stays true.

**Independent Test**: Read both documents under each value.

**Acceptance Scenarios**:

1. **Given** either value, **When** a client reads `GET /` or `GET /v3`, **Then** the Identity
   version is `v3.14`, `stable`.

---

### User Story 5 - The evidence is on record (Priority: P3)

A maintainer preparing the next release swap can see, per endpoint and per release, what was checked
and what was found — and the compatibility report states Identity per release.

**Why this priority**: The next swap starts from it. No runtime behaviour.

**Independent Test**: Read this spec's per-endpoint table and the compatibility report.

**Acceptance Scenarios**:

1. **Given** this spec, **When** a maintainer looks up any endpoint of the issue's list, **Then** it
   has a result for both releases.
2. **Given** the compatibility report, **When** a reader looks up Identity, **Then** it names
   `v3.14` for both values and the two behaviours that differ between them.

### Edge Cases

- **`cascade` values**: as upstream, `false`, `f`, `no`, `n`, `off`, `0` (any case) select the one
  token; any other value, or none, cascades.
- **Revoking a token in the middle of a chain** with cascade revokes that token only; descendants
  point at the root, not at intermediates (upstream comment, `token/provider.py`).
- **A derived token outliving its root**: Lightstack gives a rescoped token a fresh lifetime, so a
  chain member can expire after the root. A chain revocation stays in force until every token it can
  cover has expired.
- **Switching `previous` → `actual`**: chains of tokens issued under `previous` are recorded the
  same way (FR-003 applies to both values), so a cascade after the switch covers them.
- **Revoking an already revoked or expired token**: `404`, as today, both values.
- **User-wide revocation and new tokens**: a token issued after the call returns is valid; a token
  issued before it is refused, also when both fall in the same second.
- **Multiple nodes**: every revocation — single, chain, user-wide — is refused by every node as soon
  as the call returns, as SPEC-031 already guarantees for the single token.
- **PATCH naming several refused keys**: `400` naming all of them, sorted, as upstream. A `blob` that
  is not a string is reported before refused keys, and refused keys before a missing `blob`
  (upstream's schema order).
- **PATCH with a body that is not a JSON object** (malformed, `[]`, `null`): `400` with keystone's
  "Expecting to find valid JSON in request body…", as upstream. An empty body counts as `{}`.

## Requirements *(mandatory)*

### Functional Requirements

**Version**

- **FR-001**: Both values MUST advertise Identity `v3.14` with status `stable` from `GET /` and
  `GET /v3`, from the one value the version table holds for both entries.

**Token audit chain (both values)**

- **FR-002**: Every token MUST carry an audit id of its own; a token without one is never issued and needs no
  handling (Lightstack has no deployment whose tokens predate this feature). A token issued with the `token`
  method MUST also carry its chain's root: the parent's root when the parent has one, otherwise the parent's
  own audit id.
- **FR-003**: Token issue and validation responses MUST render `audit_ids` as upstream: `[own]` for a
  chain root, `[own, root]` for a derived token.
- **FR-003a**: The `token` body answered by `POST /v3/s3tokens` and `POST /v3/ec2tokens` MUST carry
  `audit_ids` with one fresh audit id, `[own]`, as upstream (`EC2_S3_Resource` issues a token of its
  own with a random audit id). Nothing else in those answers changes; the body stays a short-lived
  answer that nothing validates or revokes.

**Token revocation (`DELETE /v3/auth/tokens`)**

- **FR-004**: With `actual`, revoking a token MUST also revoke every token whose chain root is that
  token, unless the request carries a `cascade` value upstream reads as false (Edge Cases).
- **FR-005**: With `previous`, revoking a token MUST revoke that token only; `cascade` MUST be
  ignored.
- **FR-006**: Every revocation MUST be refused by every node as soon as the call returns (chain and
  user revocations given synchronised node clocks, Assumptions), and MUST stay in force until every
  token it covers has expired.

**User token revocation (`DELETE /v3/users/{user_id}/tokens`)**

- **FR-007**: With `actual`, the endpoint MUST revoke every token of the user issued before the call
  returns, answer `204`, and leave tokens issued afterwards valid.
- **FR-008**: It MUST be allowed to the user themselves and to an administrator, and `403` to anyone
  else. Authorization MUST be checked before existence, as upstream: a non-administrator naming
  another id gets `403` whether that user exists or not; an administrator naming a user that does not
  exist gets `404`.
- **FR-009**: With `previous`, the path MUST answer as one the release does not have (`404`).

**Credential update (`PATCH /v3/credentials/{id}`, both values)**

- **FR-010**: The body's `credential` object MUST contain `blob`, a string, and nothing else.
  Anything else MUST be refused with `400` and MUST change nothing. The message MUST be the first
  line of upstream's: the field, then jsonschema's message, naming every refused key
  (contracts/identity-api.md). Upstream appends jsonschema's schema and instance dump; Lightstack
  omits it, since it would echo the secret `blob` back. Where jsonschema quotes a mistyped value as
  Python writes it (`None`, `'x'`), Lightstack quotes it as the client sent it, in JSON (`null`,
  `"x"`); no client reads the value. The status, the error object's structure and the rest of the
  first line are upstream's.
- **FR-011**: A valid update MUST keep today's answer (`200`, the updated credential). Its
  authorization is unchanged: `404` for an unknown credential, `403` for another user's credential
  when the caller is not an administrator. The body is checked first, as upstream, so an invalid body
  answers `400` whoever sends it.

**Lightstack-only path**

- **FR-012**: `GET /v3/application_credentials/{id}` exists in no upstream release (Flamingo,
  Gazpacho, Hibiscus all route application credentials under `/v3/users/{user_id}/` only). It MUST
  be removed for both values and answer as a path the release does not have (`404`); the
  application credential stays readable at `GET /v3/users/{user_id}/application_credentials/{id}`.
  Git history: added 2026-03-11 (`18200fe`) beside the four planned user-scoped routes, in no plan,
  called by nothing but its own tests, and without an authorization check until 2026-11-12
  (`d81f081`).

**Everything else**

- **FR-013**: Every endpoint this spec records as unchanged or not applicable MUST answer exactly as
  it does today, under both values, apart from the `audit_ids` FR-003 and FR-003a add to token bodies.
- **FR-014**: Where the two values differ (FR-004/FR-005, FR-007–FR-009), the behaviour MUST be
  selected by the release entry the service receives (SPEC-036), never by a check of the setting's
  name in a handler.

**Verification and documentation**

- **FR-015**: Unit tests and contract tests MUST cover US1–US4 for both values, and the existing
  unit, contract and quick integration suites MUST pass for both values.
- **FR-016**: The OpenStack compatibility report MUST state Identity per value: `v3.14`, the cascade
  difference, the added user-token endpoint, the credential-update rule.

### Key Entities

- **Audit chain**: a token's own audit id plus, for a derived token, its chain's root audit id.
  Carried inside the token; read by revocation.
- **Revocation record**: what a revocation stores so every node refuses what it covers — one token,
  one chain root, or one user's tokens issued before a point in time — kept until the tokens it
  covers have expired. Shared by all nodes through the one database.
- **Release entry (Identity)**: the version (`v3.14`) and the per-release behaviour choices (cascade,
  user-token endpoint) the Identity service receives at construction.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: All 67 endpoints of the issue's list plus the added one have a recorded result for both
  releases (this spec's table) — 68 of 68.
- **SC-002**: With `actual`, revoking a chain root refuses 100% of its derived tokens on every node
  on the first request after the call returns; with `?cascade=false` and with `previous`, 0% of them.
- **SC-003**: Under both values, 100% of credential updates naming anything besides `blob` are
  refused, and 0 credentials change as a result.
- **SC-004**: With `actual`, a user ends all their sessions in one call; with `previous`, the call
  revokes nothing.
- **SC-005**: Unit, contract and quick integration suites pass for both values, with no test that
  passed before this feature failing after it.

## Assumptions

- The epic's rule decides scope: removed → removed, changed → changed, added (inside an implemented
  family) → added; families Lightstack does not implement are not added.
- "Changed in a release" means changed against the release before it. Differences Lightstack already
  had against Flamingo go to the epic's bug ticket, not here — except the missing `audit_ids`, which
  the cascade needs and which this spec brings in for every token body (FR-003, FR-003a). Found while
  checking, for that ticket:
  - a rescoped token gets a fresh lifetime; upstream keeps the parent's expiry (all three releases) —
    this is the persistence bug 2152573 describes, and the cascade (FR-004) limits but does not
    remove it;
  - a password change leaves the user's tokens valid; upstream revokes them (all three releases);
  - `GET /v3` omits `updated` (`2020-04-07T00:00:00Z` upstream);
  - an auth request naming only an unsupported method answers `400`, upstream `401`;
  - `GET /v3/auth/tokens` with a valid `X-Auth-Token` and a revoked, expired or unknown
    `X-Subject-Token` answers `401`; upstream answers `404` (the subject is not found);
  - a request body sent with a `Content-Type` other than JSON is accepted; upstream refuses it on
    every Identity endpoint with `400` "Expecting to find application/json in Content-Type header…";
  - patching an `ec2` credential: upstream requires the new `blob` to be a JSON object with `access`,
    and refuses a change to its `trust_id`, `app_cred_id`, `access_token_id` or `access_id`
    (`_validate_blob_update_keys`, all three releases); Lightstack stores any string.
- `audit_ids` are rendered for both values (FR-003): the issue's scope asks for the audit chain "as
  upstream", every upstream release renders it, and the chain must be recorded under `previous` for
  a later switch to `actual` to cascade over it.
- No delegated token kinds exist in Lightstack (only `password` and `token` authenticate), so
  upstream's delegated-token refusals are vacuously met. Adding a delegated method later inherits
  them.
- Chain and user revocations compare a token's issue instant with the revocation instant, each read
  from the clock of the node that wrote it, as upstream. Nodes are assumed to keep synchronised
  clocks (NTP), with skew well below the time a client takes between two calls. A revocation of a
  single token does not depend on clocks: it matches the token's audit id alone.
- `openstack credential set` (python-openstackclient 10.4.0) requires `--user`, `--type` and `--data` and
  sends `type` with `blob` (the refusal names only `type`, verified against a live server). Upstream Gazpacho
  and Hibiscus refuse that body with `400`, and so does Lightstack under both values (FR-010). The command
  works against neither; `docs/UPGRADING.md` says so.
- `DELETE /v3/users/{user_id}/tokens` uses Lightstack's existing self-or-admin rule for user
  sub-resources, matching upstream's `admin_or_owner`.
- One database schema serves both values (epic decision); recording chains or user-wide revocations
  may need a schema change, which then applies to both.

## Dependencies

- SPEC-036 / #673 (`api_version`, the version table, the entry each service receives) — merged into
  this branch's base.

## Out of Scope

- Extensions and resource families Lightstack does not implement (trusts, OAuth1/OAuth2, federation,
  policies, regions, limits, access rules, …).
- Endpoints upstream already had in Flamingo and Lightstack lacks, and the Flamingo-era differences
  listed under Assumptions — the epic's bug ticket.
- The version-table mechanism (#673).
- An auth-method configuration and the `503` tied to it.

# Implementation Plan: Identity — API of the actual and previous OpenStack release

**Branch**: `feature/674` | **Date**: 2026-12-15 | **Spec**: [spec.md](spec.md)
**Input**: Feature specification from `docs/specs/037-identity-release-api/spec.md`
(cobaltcore-dev/cloud-storage#674, epic #672)

## Summary

Identity is `v3.14` in both releases. This feature brings the behaviour that differs between them, and
the audit chain that behaviour rests on:

1. **Audit chain, both values.** Tokens carry `audit_ids` (`[own]` or `[own, root]`) and an exact issue
   instant (`iat_us`), and every token body renders them, the s3/ec2 bodies included (R1, R2, R9).
2. **One revocation table.** `token_revocations` (token hash) becomes `token_revocation_events`. It
   holds token, chain and user events, each with an `issued_before` instant, and every validation
   checks it with one query, as upstream's `revocation_event` (R3, R4). A token event matches by
   audit id alone, so revoking one token never depends on the nodes' clocks.
3. **Cascade, `actual`.** `DELETE /v3/auth/tokens` also writes a chain event unless `?cascade` reads
   false. Under `previous` it writes the token event only (R6).
4. **`DELETE /v3/users/{user_id}/tokens`, `actual`.** It is registered only when the entry says so,
   and checks self-or-admin, then existence, then writes the user event (R7).
5. **Credential PATCH, both values.** `blob` only, required, a string, checked before authorization
   with the first line of upstream's messages, in upstream's order (R8).
6. **The entry decides.** `apiversion.Identity` embeds the shared `v3.14` and adds two flags. `actual`
   sets both, `previous` neither (R5).

The Lightstack-only `GET /v3/application_credentials/{id}` is already removed on this branch (FR-012).

**Size:**
- 1 migration fragment pair;
- `apiversion`: one type, two entries;
- `keystone`: claims, issue paths, validation, revocation, 1 new handler, 1 rewritten handler, the
  s3/ec2 body;
- 5 new unit-test files;
- 3 test token signers updated (`mintTestToken`, the conformance test's own, the middleware's),
  covering the 13 hand-built test tokens;
- 3 contract-test files;
- 3 docs.

No new module, no new setting.

## Technical Context

**Language/Version**: Go 1.27.3 (`go.mod`). SQL for PostgreSQL 18 and SQLite (migration fragments).
Markdown.
**Primary Dependencies**: gin, `golang-jwt/jwt/v5` v5.4.0, `internal/database` over pgx and
`modernc.org/sqlite`, `crypto/rand` and `encoding/base64` (stdlib), gophercloud v1.14.1 (contract
tests). **No new module.**
**Storage**: PostgreSQL or SQLite. One fragment pair replaces `token_revocations` with
`token_revocation_events` (data-model.md). No data is carried, since nothing is deployed. The table
count stays at 78.
**Testing**: `go test` on both backends via `LIGHTSTACK_TEST_DB_URL`. Unit tests build both entries
explicitly. Two `AuthService`/`Service` pairs over one pool stand in for two nodes. Contract tests
branch on `LIGHTSTACK_API_VERSION`, and CI runs each contract job once per value (SPEC-036).
**Target Platform**: Linux server; stub mode suffices.
**Project Type**: single Go binary (web service).
**Performance Goals**: validation keeps one revocation query per request. It was a primary-key lookup
and becomes an `OR` of three indexed equalities on a table that holds only unexpired revocations.
**Constraints**:
- nothing selected by the setting's name (FR-014);
- revocations seen by every node at once through the shared database (FR-006);
- no transaction held across anything but the database;
- SQL inside `TestSQLConstructs`' allowed set; the fragment's one-key `CHECK` is spelled the same on
  both backends, because `TestSchemaParity` compares CHECKs.

**Scale/Scope**:
- new:
  - `migrations/next/<ts>-674-token-revocation-events.{postgres,sqlite}.{up,down}.sql`;
  - `internal/keystone/user_tokens.go`;
  - unit tests `internal/keystone/{token_audit,token_revocation,user_tokens,credential_update}_test.go`,
    and an s3tokens body test in `s3tokens_test.go`;
  - contract tests `test/contract/keystone/{token_revocation,user_tokens}_test.go`.
- changed, production:
  - `internal/apiversion/{apiversion.go,table.go}`;
  - `internal/keystone/auth.go`: claims, both issue paths, `AuthResponse`, `BuildTokenResponse`,
    `ValidateTokenContext`, the revocation check and write;
  - `internal/keystone/handlers.go`: `RevokeToken`, the route;
  - `internal/keystone/credentials.go`: `UpdateCredential`;
  - `internal/keystone/s3tokens.go`;
  - `internal/keystone/ec2_credentials.go`: the neutral message of `denyIfNotSelfOrAdmin`.
- changed, tests:
  - `internal/apiversion/apiversion_test.go`: `Identity.Version`;
  - `mintTestToken` (`auth_rgw_compat_test.go:572`) gains audit-id and `iat_us` defaults; the
    conformance test's signer (`identity_conformance_test.go`) moves onto it; `mintToken` in
    `internal/middleware/auth_test.go` sets both fields;
  - `test/contract/keystone/credentials_test.go`.
- docs: `docs/compatibility/OPENSTACK_COMPATIBILITY_REPORT.md`, `docs/UPGRADING.md`, `CLAUDE.md`.

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| Article / gate | Verdict | Note |
|---|---|---|
| I. API compatibility (two newest releases, `api_version`) | PASS | Every change is upstream's for its release: cascade and user-token revocation in Hibiscus, credential PATCH in Gazpacho. `audit_ids` and their s3/ec2 rendering are in all releases. No divergence is introduced and no register entry is needed. |
| II. Synchronous operations | PASS | A revocation is one `INSERT` committed before the `204`. Validation reads it on every node on the next request. |
| III. Fail-fast | PASS | A failed revocation write or check answers `503`, as today (`common.NewServiceUnavailableError`), and is never retried. |
| IV. Multi-mode | PASS | Mode-independent. |
| V. Project isolation | PASS | User-token revocation is self-or-admin, `403` before existence. Credential PATCH keeps owner-or-admin and can no longer move a credential to another project (US2). |
| VI. Single binary | PASS | No new artefact. The fragment pair applies to both backends. |
| Forbidden patterns | PASS | No global handle (the entry arrives by constructor), no queue, no stub fallback. `jwt.TimePrecision` was rejected because it is process-wide mutable state (R2). |
| Test-first (NON-NEGOTIABLE) | PASS | RED, in order: audit-claim and rendering tests; the revocation tests (cascade, `previous`, same second, clock skew, two instances); user-token tests; credential-update tests; the s3 body test; the contract tests. Each fails before its code exists. Every phase with tests closes them with an approval gate: the user reviews the test strategy before the implementation starts (constitution workflow step 2). |
| Database rules | PASS | The schema change is a fragment pair, never a numbered file. SQL is in PostgreSQL syntax within the translated set. There is no `FOR UPDATE` and no transaction across other work. Up and down run on both backends (`TestMigrationsRoundTrip`). |
| Governance | PASS | No amendment. The `UPGRADING.md` entries cover the two client-visible changes: cascade under `actual`, and PATCH refusals. |

**Post-design re-check**: unchanged.
- The design adds no package and no abstraction.
- It replaces one table with one table.
- It reuses `denyIfNotSelfOrAdmin`, `credentialOwnerOrViewer` and the existing pruning step.

## Project Structure

### Documentation (this feature)

```text
docs/specs/037-identity-release-api/
├── spec.md
├── plan.md              # this file
├── research.md          # R1–R11
├── data-model.md        # claims, revocation events, the entry
├── quickstart.md        # manual verification, both values
├── contracts/
│   └── identity-api.md  # audit_ids, DELETE auth/tokens, DELETE users/{id}/tokens, PATCH credentials
├── checklists/
│   └── requirements.md
└── tasks.md             # next phase
```

### Source Code (repository root)

```text
internal/apiversion/
├── apiversion.go          # + type Identity {Version; CascadeRevocation, UserTokens bool}; Release.Identity
└── table.go               # actual: both flags; previous: none; identity version shared

internal/keystone/
├── auth.go                # TokenClaims.AuditIDs/IssuedAtMicros; newAuditID; issue paths; AuthResponse.AuditIDs;
│                          # ValidateTokenContext refuses no audit id; tokenIsRevoked → event query;
│                          # revokeToken → revoke(ctx, event) + prune
├── handlers.go            # RevokeToken: token event (+ chain event when entry ∧ cascade); route registration
├── user_tokens.go         # NEW — RevokeUserTokens
├── credentials.go         # UpdateCredential: body schema first
├── s3tokens.go            # token body: audit_ids
└── ec2_credentials.go     # denyIfNotSelfOrAdmin: neutral 403 message

migrations/next/<ts>-674-token-revocation-events.{postgres,sqlite}.{up,down}.sql   # NEW

test/contract/keystone/
├── token_revocation_test.go   # NEW
├── user_tokens_test.go        # NEW
└── credentials_test.go        # + PATCH refusals
```

**Structure Decision**: the existing single-binary layout. Everything changes in place in
`internal/keystone` and `internal/apiversion`. One new handler file keeps the user-token endpoint next
to its tests.

## Design notes

**Issue** (R1, R2). Both paths compute `now := time.Now()`. They set `iat`/`exp` from
`now.Truncate(time.Second)` as today, and `iat_us` from `now.UnixMicro()`.
- `AuthenticatePassword` sets `AuditIDs: []string{newAuditID()}`.
- `AuthenticateToken` sets
  `AuditIDs: []string{newAuditID(), claims.AuditIDs[len(claims.AuditIDs)-1]}`, where `claims` are the
  parent's, already validated.
- Both responses render `resp.Token.AuditIDs = tokenClaims.AuditIDs`, and so does
  `BuildTokenResponse`.

**Validate** (R3). After the expiry and node-token checks:
1. `len(AuditIDs) == 0 || IssuedAtMicros == 0` → `401 invalid token`.
2. The event query with now, `iat_us`, own, root and user:
   `audit_id = own OR ((audit_chain_id = root OR user_id = user) AND issued_before_us >= iat_us)`.
   A token event ignores the instant (clock skew, R3).
3. `requireLiveProject`, as today.

**Revoke** (R3, R4, R6). `RevokeToken` validates the subject as today (`404` mapping unchanged).
- It builds the token event from the subject's own id.
- If `svc.release.Identity.CascadeRevocation` is set and `cascadeRequested(c.Query("cascade"))`, it
  adds the chain event with the same id.
- `authService.revoke(ctx, events...)` inserts them in one statement, with one `revoked_at` and
  `expires_at_unix = revoked_at + ttl + 1800`, then prunes expired rows as today.

**User tokens** (R7). Registered on `mgmt` under
`if svc.release.Identity.UserTokens { mgmt.DELETE("/users/:id/tokens", svc.RevokeUserTokens) }`.
`denyIfNotSelfOrAdmin` → `SELECT 1 FROM users WHERE id = $1` (`404 user`) → `revoke(ctx, userEvent)`
→ `204`.

**Credential PATCH** (R8). An empty body counts as `{}`. Otherwise the body must decode as a JSON
object, or it gets keystone's "Expecting to find valid JSON in request body…". `credential` is decoded
as `map[string]json.RawMessage`. The check order is upstream's:
1. malformed JSON, or not an object;
2. `credential` is missing;
3. `credential` is not an object;
4. `blob` is present but not a string;
5. other keys, all named, sorted;
6. `blob` is missing.

A mistyped value in a message is quoted as the client sent it, in JSON; refused key names are quoted
as Python quotes them (R8). After that come
`credentialOwnerOrViewer` and the existing `UPDATE`, unchanged.

**Migration fragment**. Created with `make migration-fragment TICKET=674 NAME=token-revocation-events`.
Up: `DROP TABLE token_revocations` and its index, then `CREATE TABLE token_revocation_events` plus four
indexes. Down: the reverse. The SQLite file is `STRICT` and needs no foreign-keys-off header, since no
foreign key is involved.

## Complexity Tracking

No violations to justify.

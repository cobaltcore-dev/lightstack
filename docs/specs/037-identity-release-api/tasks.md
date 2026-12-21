---

description: "Task list for SPEC-037: Identity — API of the actual and previous OpenStack release"
---

# Tasks: Identity — API of the actual and previous OpenStack release

**Input**: `docs/specs/037-identity-release-api/` — plan.md, spec.md, research.md (R1–R11), data-model.md,
contracts/identity-api.md, quickstart.md
**Prerequisites**: SPEC-036 (`api_version`, `internal/apiversion`) in the branch base; FR-012 (removal of
`GET /v3/application_credentials/{id}`) already done on this branch (commit `3fc3157`).

**Tests**: mandatory. Constitution Article III (test-first, NON-NEGOTIABLE) and FR-015. Every phase
with tests runs: RED tests → confirm they fail for the right reason → **approval gate** (the user
reviews the test strategy, constitution workflow step 2) → implementation → green.

**Test commands** (used throughout):
- PostgreSQL: `make db-up`, then
  `LIGHTSTACK_TEST_DB_URL='postgres://lightstack:secret@localhost:5432/lightstack?sslmode=disable' go test -p 1 ./internal/...`
- SQLite: `LIGHTSTACK_TEST_DB_URL='sqlite:///tmp/ls-test/t.db' go test -p 1 ./internal/...`
- Per-release unit tests build both entries: `testRelease` (`apiversiontest.Actual()`,
  `internal/keystone/release_test.go`) and `apiversion.Select(apiversion.Previous)`.
- Test engines that assert `405` set `r.HandleMethodNotAllowed = true`, as `cmd/lightstack/main.go:817`
  does; `gin.New()` leaves it off and answers `404`.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: parallelizable (different file, no dependency on an incomplete task)
- **[Story]**: US1–US5 from spec.md

---

## Phase 1: Setup

**Purpose**: the schema fragment the revocation work stands on.

- [X] T001 Create the fragment pair with `make migration-fragment TICKET=674 NAME=token-revocation-events`
  (four empty files `migrations/next/<ts>-674-token-revocation-events.{postgres,sqlite}.{up,down}.sql`)
- [X] T002 Fill `migrations/next/<ts>-674-token-revocation-events.postgres.up.sql`:
  `DROP INDEX IF EXISTS idx_token_revocations_expires_at; DROP TABLE token_revocations;` then
  `CREATE TABLE token_revocation_events` exactly as data-model.md (columns `id uuid PRIMARY KEY DEFAULT
  gen_random_uuid()`, `audit_id text`, `audit_chain_id text`, `user_id uuid`, `issued_before_us bigint NOT
  NULL`, `expires_at_unix bigint NOT NULL`, the one-key CHECK of data-model.md (a `CASE` sum, the same on
  both backends)) and four indexes `idx_token_revocation_events_{audit_id,audit_chain_id,user_id,expires_at}`. Down:
  drop the new table, recreate `token_revocations` and `idx_token_revocations_expires_at` exactly as
  `migrations/001_baseline.postgres.up.sql:184` and `:933`
- [X] T003 [P] Fill the SQLite pair `migrations/next/<ts>-674-token-revocation-events.sqlite.{up,down}.sql`
  the same way: `TEXT` id `DEFAULT (gen_random_uuid())`, `INTEGER` instants, the same one-key CHECK,
  `STRICT`; down recreates `token_revocations` as `migrations/001_baseline.sqlite.up.sql:203` and
  `:1007`. No foreign-keys-off header (no foreign key involved)
- [X] T004 Run `go test -p 1 ./internal/database/...` with each `LIGHTSTACK_TEST_DB_URL`. This is the
  constitution's gate "migrations up and down on both backends": `TestMigrationsRoundTrip` applies the
  fragment up and down, and `TestSchemaParity` must be green with the table count still 78. Update any
  test or doc that names `token_revocations` (`grep -rn token_revocations internal docs migrations/README.md`)

---

## Phase 2: Foundational (blocking for US1 and US3)

**Purpose**: the version-table flags, the audit chain in the claims, the event query in validation and
the event write. US2 does not depend on this phase and may start in parallel with it.

**⚠️ CRITICAL**: US1 and US3 cannot start until this phase is complete.

### Tests (RED first)

- [X] T005 [P] RED: in `internal/apiversion/apiversion_test.go` add a test that `Select(Actual)` has
  `Identity.CascadeRevocation` and `Identity.UserTokens` true, `Select(Previous)` both false, and both
  entries' `Identity.Version` equal `{v3.14, stable}`; change the map at line 84 to `r.Identity.Version`
  and line 165 to compare `s.Identity.Version` with `r.Identity.Version`
- [X] T006 [P] RED: create `internal/keystone/token_audit_test.go`:
  - a password token's claims hold `AuditIDs` of length 1, 22 characters, base64url, distinct across
    two issues; `IssuedAtMicros` within the call's window and `IssuedAt.Unix() == IssuedAtMicros/1e6`;
  - a token from A by the `token` method holds `[own, A.own]`; a token from that one holds
    `[own', A.own]` (three generations, root carried);
  - `POST /v3/auth/tokens` and `GET /v3/auth/tokens` bodies render `token.audit_ids` equal to the claim,
    for both entries;
  - `ValidateTokenContext` refuses a correctly signed token with no `audit_ids` or with
    `iat_us == 0` (`401`).
- [X] T007 [P] RED: create `internal/keystone/token_revocation_test.go` (foundation part, written against
  `AuthService` directly):
  - a token event revokes exactly that token (`ValidateTokenContext` → `401`), another token of the
    same user stays valid;
  - **clock skew**: a token whose `IssuedAtMicros` is 5 s ahead of the revoking node's clock is still
    refused by its token event (a token event matches by audit id alone, R3);
  - a user event at instant T refuses a token with `iat_us <= T` and accepts one with `iat_us > T`,
    both inside the same second (construct claims with explicit `IssuedAtMicros`);
  - rows are written with `expires_at_unix = revoked_at + token_ttl + 1800`, and an expired row is
    pruned by the next revocation;
  - two `AuthService` instances over one pool: a revocation through one is refused by the other on the
    next call (two nodes).
- [X] T008 Approval gate: run `internal/apiversion/apiversion_test.go`,
  `internal/keystone/token_audit_test.go` and `internal/keystone/token_revocation_test.go` (T005–T007),
  confirm each fails for the missing field, type or function (compile errors naming them, then
  assertion failures), and review the test strategy with the user. No implementation before approval

### Implementation

- [X] T009 Add `type Identity struct { Version; CascadeRevocation, UserTokens bool }` to
  `internal/apiversion/apiversion.go`, change `Release.Identity` to `Identity`; in
  `internal/apiversion/table.go` set `actual.Identity = Identity{Version: identity, CascadeRevocation:
  true, UserTokens: true}` and `previous.Identity = Identity{Version: identity}`, and extend the swap
  comment (the flags move with the entry names); update `internal/apiversion/apiversiontest/synthetic.go:12`
  to `apiversion.Identity{Version: apiversion.Version{...}}`; pass `rel.Identity.Version` where a
  `Version` is expected: `internal/keystone/version_documents_test.go:18`,
  `cmd/lightstack/identity_root_test.go:24`, `test/contract/version_table_test.go:50-51`.
  `cmd/lightstack/main.go:830` and `internal/keystone/handlers.go:180` compile unchanged through the
  embedding. T005 green; `go vet ./...` clean
- [X] T010 Give `mintTestToken` (`internal/keystone/auth_rgw_compat_test.go:572`) defaults: when
  `claims.AuditIDs` is empty set `[]string{newAuditID()}`, when `claims.IssuedAtMicros` is 0 set it from
  `claims.IssuedAt` (else `time.Now()`). Move the signer of its own in
  `internal/keystone/identity_conformance_test.go` onto `mintTestToken`. The other keystone sites
  (`project_domain_test.go`, `delete_project_test.go`, the rest of `auth_rgw_compat_test.go`) already
  call it and need no change. No new helper
- [X] T011 [P] In `internal/middleware/auth_test.go` `mintToken` (line 30) set `AuditIDs:
  []string{"<22-char fixed id>"}` and `IssuedAtMicros: time.Now().UnixMicro()` (a different package;
  the keystone helper is not reachable)
- [X] T012 In `internal/keystone/auth.go`: add `AuditIDs []string \`json:"audit_ids"\`` and
  `IssuedAtMicros int64 \`json:"iat_us"\`` to `TokenClaims` (line 25); add `newAuditID()` (16 bytes
  `crypto/rand`, `base64.RawURLEncoding`); in `AuthenticatePassword` (line 376) and `AuthenticateToken`
  (line 580) take `now := time.Now()`, keep `iat`/`exp` from `now.Truncate(time.Second)`, set
  `IssuedAtMicros: now.UnixMicro()`, and set `AuditIDs` to `[new]` resp. `[new, parent.AuditIDs[len-1]]`
- [X] T013 Add `AuditIDs []string \`json:"audit_ids"\`` to the token object of `AuthResponse`
  (`internal/keystone/auth.go:212`) and fill it in both issue paths and in `BuildTokenResponse` (line 702)
- [X] T014 In `ValidateTokenContext` (`internal/keystone/auth.go:849`) refuse
  `len(claims.AuditIDs) == 0 || claims.IssuedAtMicros == 0` with `401 invalid token` after the
  expiry and node-token checks and before the revocation check. T006 green; the existing suites green
  with T010/T011
- [X] T015 Replace `tokenIsRevoked` (`internal/keystone/auth.go:921`) with a check by claims running
  research.md R3's single query — `expires_at_unix > now AND (audit_id = own OR ((audit_chain_id = root
  OR user_id = user) AND issued_before_us >= iat_us))` — keeping the nil-pool short-circuit and the
  `503` on error; call it from `ValidateTokenContext` (line 876) with the parsed claims
- [X] T016 Replace `revokeToken` (`internal/keystone/auth.go:941`) with
  `revoke(ctx, events ...revocationEvent)`: one multi-row `INSERT INTO token_revocation_events
  (audit_id, audit_chain_id, user_id, issued_before_us, expires_at_unix)` with one `revoked_at`
  (`time.Now()`), `issued_before_us = revoked_at.UnixMicro()`,
  `expires_at_unix = revoked_at.Unix() + int64(s.tokenTTL.Seconds()) + 1800`, then the existing prune
  against the new table; `503` on write failure as today. Drop the `crypto/sha256`/`encoding/hex`
  imports if nothing else uses them. Adapt the `RevokeToken` call in `internal/keystone/handlers.go:353`
  to write the token event (own id) only — cascade comes in US1. T007 green;
  `TestTokenRevokeUnknownToken` keeps its assertions

**Checkpoint**: tokens carry the audit chain under both values; single-token revocation works through
the event table on every node, independent of clocks; the version table carries the two flags.
`make lint` clean.

---

## Phase 3: User Story 1 — Revoking a token ends what was derived from it (P1) 🎯 MVP

**Goal**: under `actual`, `DELETE /v3/auth/tokens` revokes the token's chain unless `?cascade` reads
false; under `previous`, the one token. s3/ec2 bodies carry a fresh `audit_ids`.

**Independent Test**: quickstart.md steps 3–4 under both values; A/B/C table in
contracts/identity-api.md.

### Tests for User Story 1 (RED first)

- [X] T017 [P] [US1] RED: add to `internal/keystone/token_revocation_test.go`, through the router
  (`NewService(testPool, release, authSvc).RegisterRoutes`) for each entry, chain A (password) → B → C:
  - `actual`, revoke A: A, B, C all `401` on `GET /v3/auth/tokens`;
  - `actual`, revoke A with `?cascade=` each of `false`, `F`, `no`, `N`, `off`, `0`, ` False `: only A
    refused;
  - `actual`, `?cascade=true`, `yes`, `maybe`, empty: all three refused;
  - `actual`, revoke B: B refused, A and C valid (middle of chain);
  - `previous`, revoke A, with and without `?cascade=true`: only A refused;
  - **release switch**: A → B → C issued through a `previous` `Service`, A revoked through an `actual`
    `Service` over the same `AuthService`: all three refused (spec Edge Cases);
  - both entries: revoking an already revoked or expired token → `404`;
  - the two-instance setup: the cascade through one `Service` is refused by the other.
- [X] T018 [P] [US1] RED: create `internal/keystone/s3tokens_test.go` (request signing as in
  `s3tokens_disabled_test.go`) and assert that two accepted `POST /v3/s3tokens`
  requests (and one `POST /v3/ec2tokens`) answer `token.audit_ids` with exactly one 22-character entry,
  different between the answers, and that nothing is written to `token_revocation_events`
- [X] T019 [P] [US1] RED: create `test/contract/keystone/token_revocation_test.go` (gophercloud v1.14.1,
  raw HTTP for `?cascade`): the A/B/C chain, `audit_ids` lengths 1/2/2 with the shared root, and the
  per-value expectations of contracts/identity-api.md, selecting the expectation from
  `apiversion.Select(os.Getenv("LIGHTSTACK_API_VERSION"))`'s `Identity.CascadeRevocation` as
  `test/contract/version_table_test.go:21` does
- [X] T020 [US1] Approval gate: `internal/keystone/token_revocation_test.go`,
  `internal/keystone/s3tokens_test.go` and `test/contract/keystone/token_revocation_test.go`
  (T017–T019) fail for the right reason (the contract test against a server built before T021);
  review with the user

### Implementation for User Story 1

- [X] T021 [US1] Add `cascadeRequested(v string) bool` in `internal/keystone/handlers.go`
  (lower-case, trim; `0 f false n no off` → false, everything else and absent → true, R6)
- [X] T022 [US1] In `RevokeToken` (`internal/keystone/handlers.go:330`): after validating the subject,
  build the token event from `claims.AuditIDs[0]`; when `svc.release.Identity.CascadeRevocation &&
  cascadeRequested(c.Query("cascade"))` also add the chain event with the same id; one
  `svc.authService.revoke(ctx, events...)`. Update the handler comment (SPEC-031 → events, SPEC-037).
  No check of the release name (FR-014). T017 green
- [X] T023 [US1] In `validateSignedRequest`'s `token` body (`internal/keystone/s3tokens.go:268`) add
  `"audit_ids": []string{newAuditID()}` (R9). T018 green

**Checkpoint**: US1 complete under both values; T019 green against a server started with each value.

---

## Phase 4: User Story 2 — A credential's type, owner and project cannot be rewritten (P1)

**Goal**: `PATCH /v3/credentials/{id}` accepts `{"credential": {"blob": "<string>"}}` only, under both
values, checked before authorization, with the first line of upstream's messages in upstream's order.

**Independent Test**: quickstart.md step 6; the body table of contracts/identity-api.md.

**Depends on**: nothing in Phase 2 — can run in parallel with it.

### Tests for User Story 2 (RED first)

- [X] T024 [P] [US2] RED: create `internal/keystone/credential_update_test.go`, each case for both
  entries, seeding a credential as `TestUpdateCredentialWritesOnlyTheAddressedRow`
  (`internal/keystone/update_statement_test.go:199`) does, then reading `blob`, `type`, `user_id`,
  `project_id` back unchanged after every `400`. One case per row of the contract's PATCH table, each
  asserting the exact `error.message`:
  - malformed JSON, `[]`, `null`, `"x"` → "Expecting to find valid JSON in request body. The server could not
    comply with the request since it is either malformed or otherwise incorrect. The client is assumed to be
    in error.";
  - `{}` and an empty body → "'credential' is a required property";
  - `{"credential": "x"}` → `Invalid input for field 'credential': "x" is not of type 'object'`;
    `{"credential": null}` → "… null is not of type 'object'"; the value is quoted as sent, in JSON
    (T046);
  - `blob` of `1`, `1e6`, `true`, `null`, `{"b":1,"a":[2,"x"]}` → "Invalid input for field
    'credential/blob': 1 is not of type 'string'" with each value as sent; also with `project_id` beside
    it (the type error wins);
  - `blob` + `project_id` → "Invalid input for field 'credential': Additional properties are not allowed
    ('project_id' was unexpected)"; `blob` + `user_id` + `type` + `id` → "('id', 'type', 'user_id' were
    unexpected)"; an unknown key → named the same way;
  - `{"credential": {"type": "t"}}` (no `blob`) → "… ('type' was unexpected)": refused keys come before
    the missing `blob`;
  - `{"credential": {}}` → "Invalid input for field 'credential': 'blob' is a required property";
  - a non-owner non-admin with a bad body → `400` (body before authorization); with a valid body →
    `403`; an unknown id with a valid body → `404`;
  - `{"credential": {"blob": "x"}}` → `200`, today's shape; a top-level key beside `credential` is
    ignored (`200`).
- [X] T025 [P] [US2] RED: in `test/contract/keystone/credentials_test.go` add
  `TestKeystoneUpdateCredentialRefusesOtherKeys_Contract`: `blob` + `project_id` → `400` with the
  "('project_id' was unexpected)" message, then `GET` shows the old blob and project; the existing
  `TestKeystoneUpdateCredential_Contract` (line 122) stays green (it sends `blob` only)
- [X] T026 [US2] Approval gate: `internal/keystone/credential_update_test.go` and
  `test/contract/keystone/credentials_test.go` (T024–T025) fail for the right reason (the refusals
  answer `200` today); review with the user

### Implementation for User Story 2

- [X] T027 [US2] Rewrite `UpdateCredential` (`internal/keystone/credentials.go:190`) with research.md
  R8's six checks in order:
  1. read the body; an empty one counts as `{}`; malformed JSON or a non-object → keystone's "Expecting
     to find valid JSON in request body…";
  2. `credential` missing;
  3. `credential` decoded as `map[string]json.RawMessage`, not an object;
  4. `blob` present but not a JSON string;
  5. other keys, all named, `sort.Strings`, "was"/"were" by count;
  6. `blob` missing.

  Refused key names are quoted by `pyString`, as Python quotes a str; a mistyped value is quoted as
  sent (T046 replaced the first helper, `pyRepr`). Only then
  `svc.credentialOwnerOrViewer(c, credID)` and the existing `common.SQLUpdate` path. Remove the now
  unreachable "no fields to update" branch. T024 green

**Checkpoint**: US2 complete under both values; T025 green against a server.

---

## Phase 5: User Story 3 — A user ends all their sessions (P2)

**Goal**: `DELETE /v3/users/{user_id}/tokens` under `actual` only: self-or-admin (`403` before `404`),
one user event, `204`.

**Independent Test**: quickstart.md step 5 under both values; the caller table of
contracts/identity-api.md.

**Depends on**: Phase 2 (event table, `revoke`, `iat_us`, `Identity.UserTokens`).

### Tests for User Story 3 (RED first)

- [X] T028 [P] [US3] RED: create `internal/keystone/user_tokens_test.go`, on an engine with
  `HandleMethodNotAllowed = true`:
  - `actual`, user with two tokens calls it for themselves → `204`; both tokens (the caller's included)
    `401`; a token issued after the call (same second, explicit `iat_us`) valid; a fresh password login
    valid;
  - `actual`, admin for another user → `204`, that user's tokens refused, the admin's token valid;
  - `actual`, non-admin for another existing user and for a non-existent well-formed id → `403`,
    nothing written to `token_revocation_events`;
  - `actual`, admin for a non-existent well-formed id → `404` (`user`); admin with a malformed id → `404`;
  - `actual`, `GET /v3/users/{id}/tokens` → `405`. (No token → `401` is the real auth middleware's
    answer, which this package's tests cannot wire — `internal/middleware` imports `keystone` — so
    T030 covers it against the running stack);
  - `previous` router → `404` for `DELETE` and `GET`, nothing written;
  - the two-instance setup: the revocation through one `Service` is refused by the other.
- [X] T029 [P] [US3] RED: in `internal/keystone/routes_wiring_test.go` add a test that reads the engine's
  `r.Routes()` after `RegisterRoutes`: `DELETE /v3/users/:id/tokens` present for `testRelease`, absent for
  `apiversion.Select(apiversion.Previous)`
- [X] T030 [P] [US3] RED: create `test/contract/keystone/user_tokens_test.go`: a scratch user with two
  tokens, the self call and its effect, another user's `403`, `405` for `GET`, `401` without a token,
  an administrator's call; under `previous`
  (`Identity.UserTokens` false from the selected entry) a `404` and both tokens still valid
- [X] T031 [P] [US3] RED: assert the `403` message of `denyIfNotSelfOrAdmin` reads "cannot manage another
  user's resources" in an existing EC2/application-credential authz test in
  `internal/keystone/identity_authz_gates_test.go` (no test pins the old text today)
- [X] T032 [US3] Approval gate: `internal/keystone/user_tokens_test.go`,
  `internal/keystone/routes_wiring_test.go`, `test/contract/keystone/user_tokens_test.go` and
  `internal/keystone/identity_authz_gates_test.go` (T028–T031) fail for the right reason; review with
  the user

### Implementation for User Story 3

- [X] T033 [US3] Change the `403` message of `denyIfNotSelfOrAdmin`
  (`internal/keystone/ec2_credentials.go:59`) to "cannot manage another user's resources" (R7). T031 green
- [X] T034 [US3] Create `internal/keystone/user_tokens.go` with `func (svc *Service) RevokeUserTokens(c
  *gin.Context)`: `denyIfNotSelfOrAdmin(c, c.Param("id"))` → `SELECT id FROM users WHERE id = $1`
  (`database.ErrNoRows` → `common.NewIdentityNotFoundError("user", id)`, other error → `503`) →
  `svc.authService.revoke(ctx, revocationEvent{UserID: <the id read back>})` → `204`
- [X] T035 [US3] Register it in `RegisterRoutes` (`internal/keystone/handlers.go`, beside the user
  sub-resources at lines 86–95): `if svc.release.Identity.UserTokens { mgmt.DELETE("/users/:id/tokens",
  svc.RevokeUserTokens) // self-or-admin }`. T028, T029 green

**Checkpoint**: US3 complete; T030 green against a server started with each value.

---

## Phase 6: User Story 4 — Both values advertise the right Identity version (P2)

**Goal**: `v3.14`, `stable`, from `GET /` and `GET /v3` under both values, guarded.

**Independent Test**: read both documents under each value.

- [X] T036 [US4] Run the existing guards after T009 — they already cover every entry
  (`apiversiontest.Entries`: actual, previous, synthetic): `TestIdentityVersionDocument`
  (`internal/keystone/version_documents_test.go`), the root document test
  (`cmd/lightstack/identity_root_test.go`), and `test/contract/version_table_test.go` against a server
  per value. No new test: FR-001 is guarded as is

**Checkpoint**: US4 guarded.

---

## Phase 7: User Story 5 — The evidence is on record (P3)

**Goal**: the compatibility report and upgrade notes state Identity per value.

**Independent Test**: read spec.md's per-endpoint table and the compatibility report.

- [X] T037 [P] [US5] In `docs/compatibility/OPENSTACK_COMPATIBILITY_REPORT.md` section "1. Keystone
  (Identity Service v3)" (line 42): Identity `v3.14` for both values; under `actual` the cascade on
  `DELETE /v3/auth/tokens` (`?cascade=false`) and `DELETE /v3/users/{user_id}/tokens`; under both the
  credential PATCH rule and `audit_ids` in every token body, the s3/ec2 bodies included; the removed
  `GET /v3/application_credentials/{id}`; adjust the Keystone row of the summary table (line 29) if the
  endpoint count changes
- [X] T038 [P] [US5] In `docs/UPGRADING.md` add the entries of R11:
  - under `actual`, revoking a token also ends the tokens derived from it (`?cascade=false` for the old
    behaviour);
  - credential PATCH refuses anything but `blob` (`400`), and a bad body answers `400` before `403`;
  - `openstack credential set` (python-openstackclient 10.4.0 sends `type`) is refused
    under both values, as by upstream Gazpacho and Hibiscus. Update a credential's secret with a raw
    `PATCH {"credential": {"blob": …}}`, or delete it and create it again;
  - tokens now carry `audit_ids`;
  - multi-node: chain and user revocations assume synchronised node clocks (NTP), as upstream.

  The removed `GET /v3/application_credentials/{id}` is already documented (`docs/UPGRADING.md:378`)
- [X] T039 [P] [US5] In `CLAUDE.md`'s JWT Authentication paragraph replace "No token database - tokens
  are stateless" with the actual model: stateless HMAC tokens carrying `audit_ids` and `iat_us`,
  revoked through one table `token_revocation_events` (token, chain and user events) checked on every
  validation; a token event matches by audit id alone

---

## Phase 8: Polish & Cross-Cutting

- [X] T040 `make fmt` and `make lint` (0 issues); `go vet ./...`
- [X] T041 Full unit suite on both backends (`go test -p 1 ./internal/...` with each
  `LIGHTSTACK_TEST_DB_URL`); `TestSQLConstructs` green
- [X] T042 Contract suite `test/contract/...` against a server started with `actual`, then with
  `previous` (`LIGHTSTACK_API_VERSION` set for both server and tests); `./test/quick_test.sh` and the
  CLI conformance suite for each value: `./test/cli/bin/run.sh`, then the gate `./test/cli/bin/coverage.sh`
  (its keystone manifest includes `keystone.token.revoke`; it has no `credential set` or user-token case)
- [X] T043 Run quickstart.md steps 2–6 by hand for each value and compare with its expected results,
  including the `openstack credential set` check of step 6. Record the exact key list the command's
  `400` names. If it differs from `type`, `user_id`, correct contracts/identity-api.md, quickstart.md
  and `docs/UPGRADING.md`
- [X] T044 Grep for leftovers: `grep -rn 'token_revocations\|revokeToken\|tokenIsRevoked' --include='*.go'
  . ` returns only the baseline migrations; no handler compares `release.Name` (FR-014)
- [X] T045 Tick the done items in the issue's `## Checklist` comment
  (cloud-storage#674, comment 7737514071), preserving existing ticks

## Phase 9: Branch review follow-up (2026-12-16)

The branch review (`2026-12-16-review.md`) and the problems of the same kind found while fixing it.

- [X] T046 Quote a mistyped value as the client sent it, in JSON: `notOfType` writes `string(raw)`;
  `pyRepr`, `pyReprValue` and `pyNumber` are deleted, `pyString` stays for key names. The emulation
  differed from CPython on a lone surrogate and a repeated key, and no client reads the value. Spec
  FR-010, research R8, the contract, plan.md and `HOST_TESTING.md` §2.7 follow
- [X] T047 Test the new error paths: `TestRevocationFailsClosed` (`503` from `DELETE /v3/auth/tokens`
  and `DELETE /v3/users/{id}/tokens` when no event can be written), `TestRevokeUserTokensLookupFailure`
  (`500`, nothing written), `TestUpdateCredentialUnreadableBody` (`400`, nothing written)
- [X] T048 One existence lookup: `rowExistsOr404` with `userExistsQuery` / `domainExistsQuery`
  replaces the five copied EXISTS-then-`existsOr404` blocks (`UpdateUser`, `GetUserProjects`,
  `GetUserGroups`, `UpdateDomain`, `GetDomainConfig`) and `RevokeUserTokens`' own lookup, whose failure
  is now `500` like the others
- [X] T049 Functions of at most about 15 lines in the code this feature wrote: `credentialUpdateBlob`
  (named results, `requestObject`, `jsonString`), `UpdateCredential` (`storeCredentialBlob`),
  `ValidateTokenContext` (`parseUserToken`, `userTokenRefusal`), `tokenIsRevoked`
  (`revokedTokenQuery`), `revoke` (`revocationInsert`, `pruneRevocations`), `RevokeToken`
  (`revocableSubject`, `revocationEvents`), `pyString` (`pyQuote`, `pyEscape`)
- [X] T050 Tests: `assertRefused` requires `401` "token has been revoked", so a failing query no
  longer passes for a revocation; `TestPyString` (was `TestPyRepr`) covers `\r`, `\u2028` and
  `\U000e0001`, expectations from CPython 3.13
- [X] T051 Contract tests: `issueToken` and a new `passwordIdentity` serve `createMemberUser` and the
  user-tokens test, which built their auth bodies and token requests by hand
- [X] T052 Docs: the compatibility report says "the first line of keystone's schema message";
  `docs/UPGRADING.md`'s credential section reflowed; prose lines over 120 characters reflowed;
  `HOST_TESTING.md` names the revocation tests that exist (`TestRevoke*`, `TestRevocation*`)

---

## Dependencies & Execution Order

### Phase dependencies

- **Setup (T001–T004)**: none.
- **Foundational (T005–T016)**: T007 and T015–T016 need Setup (the table). The gate T008 precedes every
  implementation task of the phase.
- **US1 (T017–T023)**: needs Foundational.
- **US2 (T024–T027)**: needs nothing — can start on day one, in parallel with Setup/Foundational.
- **US3 (T028–T035)**: needs Foundational. Independent of US1 (different handler, different file);
  shares `token_revocation_test.go` helpers only by reading them.
- **US4 (T036)**: needs T009.
- **US5 (T037–T039)**: after the behaviour it documents (US1–US3).
- **Polish (T040–T045)**: after everything.
- **Review follow-up (T046–T052)**: after Polish.

### Within each story

RED test tasks → confirm they fail for the right reason → approval gate → implementation → green. The
contract tests (T019, T025, T030) go RED against a server built before the implementation.

### Story order

```text
Setup ─┐
       ├─ Foundational ─┬─ US1 (P1, MVP) ─┐
       │                ├─ US3 (P2) ──────┼─ US5 ─ Polish
       │                └─ US4 (P2) ──────┘
US2 (P1) ─────────────────────────────────┘
```

## Parallel Opportunities

- T002 / T003 (the two backends' fragments).
- T005, T006, T007 (RED tests in different files); T010 / T011 after the gate.
- US2 entirely in parallel with Phases 1–2.
- Within US1: T017, T018, T019.
- Within US3: T028, T029, T030, T031.
- US1 and US3 after Foundational. Both touch `handlers.go` in different functions (T022 edits
  `RevokeToken`, T035 edits `RegisterRoutes`); if separate agents run them, do those two edits one after
  the other.
- T037, T038, T039.

### Example: US1 in parallel

```text
Task: "T017 [US1] cascade/previous/middle-of-chain/release-switch tests in internal/keystone/token_revocation_test.go"
Task: "T018 [US1] s3/ec2 audit_ids body test in internal/keystone/s3tokens_test.go"
Task: "T019 [US1] contract test test/contract/keystone/token_revocation_test.go"
```

### Example: US3 in parallel

```text
Task: "T028 [US3] internal/keystone/user_tokens_test.go"
Task: "T029 [US3] route presence per entry in internal/keystone/routes_wiring_test.go"
Task: "T030 [US3] test/contract/keystone/user_tokens_test.go"
```

## Implementation Strategy

### MVP (US1)

1. Setup (T001–T004), Foundational (T005–T016).
2. US1 (T017–T023). Stop: quickstart steps 3–4 under both values. This is the one security change.

### Incremental

1. US2 at any point (independent; small).
2. US3 after Foundational.
3. US4 guard, US5 docs.
4. Polish: lint, both backends, contract, quick and CLI suites per value, quickstart by hand.

### Counts

| Phase | Tasks |
|---|---|
| Setup | 4 (T001–T004) |
| Foundational | 12 (T005–T016, gate T008) |
| US1 | 7 (T017–T023, gate T020) |
| US2 | 4 (T024–T027, gate T026) |
| US3 | 8 (T028–T035, gate T032) |
| US4 | 1 (T036) |
| US5 | 3 (T037–T039) |
| Polish | 6 (T040–T045) |
| Review follow-up | 7 (T046–T052) |
| **Total** | **52** |

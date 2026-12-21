# Data Model: Identity — API of the actual and previous OpenStack release

## Token claims (`internal/keystone/auth.go` `TokenClaims`)

| Claim | Go field | Type | New | Rule |
|---|---|---|---|---|
| `user_id`, `user_name`, `methods`, `project_id`, `roles`, `iat`, `exp`, `sub` | as today | | | unchanged |
| `audit_ids` | `AuditIDs` | `[]string` | yes | `[own]` (password), `[own, root]` (token method). `root` = the parent's last entry. Each id: 22 characters, base64url of 16 random bytes (R1). Required: a token without it is refused, `401`. |
| `iat_us` | `IssuedAtMicros` | `int64` | yes | issue instant, Unix microseconds; `iat` is the same instant truncated to the second (R2). Required with `audit_ids`. |

Derived values used by revocation:

- **own** = `audit_ids[0]`
- **root** = `audit_ids[len-1]` (= own for a root token)

The token's lifecycle doesn't change. It is issued, then validated until `exp` or revocation, then
refused. A token issued with the `token` method is a new token; its parent stays valid.

## Revocation event (`token_revocation_events`, replaces `token_revocations`)

| Column | PostgreSQL | SQLite | Null | Meaning |
|---|---|---|---|---|
| `id` | `uuid` PK, `DEFAULT gen_random_uuid()` | `TEXT` PK, `DEFAULT (gen_random_uuid())` | no | row id |
| `audit_id` | `text` | `TEXT` | yes | token event: revokes the token whose own id this is |
| `audit_chain_id` | `text` | `TEXT` | yes | chain event: revokes every token whose root this is |
| `user_id` | `uuid` | `TEXT` | yes | user event: revokes every token of this user |
| `issued_before_us` | `bigint` | `INTEGER` | no | revocation instant, Unix µs. A chain or user event covers tokens with `iat_us <= issued_before_us`; a token event matches by `audit_id` alone (R3, clock skew) |
| `expires_at_unix` | `bigint` | `INTEGER` | no | `revoked_at + token_ttl + 1800`; the row is pruned after it (R4) |

Constraints and indexes:

- Exactly one of `audit_id`, `audit_chain_id` and `user_id` is set, by one CHECK spelled the same on
  both backends (`TestSchemaParity` compares CHECKs):
  `(CASE WHEN audit_id IS NULL THEN 0 ELSE 1 END + CASE WHEN audit_chain_id IS NULL THEN 0 ELSE 1 END
  + CASE WHEN user_id IS NULL THEN 0 ELSE 1 END) = 1`.
- `user_id` has no foreign key: a deleted user's events expire on their own, and a user id is never
  reused.
- Indexes: `audit_id`, `audit_chain_id`, `user_id` and `expires_at_unix`. Validation's single query
  (`audit_id = own OR ((audit_chain_id = root OR user_id = user) AND issued_before_us >= iat_us)`)
  uses the first three; pruning uses the fourth.
- SQLite table `STRICT`, like every other.

Schema change: one fragment pair in `migrations/next/`,
`make migration-fragment TICKET=674 NAME=token-revocation-events`. Up drops `token_revocations` and
creates this table. Down restores `token_revocations` with its index and drops this table. No data is
carried: nothing is deployed, and a revocation outlives at most one token lifetime. The table count
stays at 78.

Event lifecycle: written by a revocation, never updated, and deleted by the pruning step of a later
revocation once `expires_at_unix <= now`.

## Version-table entry (`internal/apiversion`)

```go
type Identity struct {
    Version                 // v3.14, stable — the one shared value, both entries
    CascadeRevocation bool  // actual: true   previous: false
    UserTokens        bool  // actual: true   previous: false
}

type Release struct {
    Name     string
    Identity Identity // was Version
    ...
}
```

Rules:
- The `identity` version stays one variable referenced by both entries (FR-001).
- The flags are written in each entry, because they differ between the releases.
- A newer release swap moves them with the entry names (`table.go` comment).

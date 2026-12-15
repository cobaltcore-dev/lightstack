-- #674: the SQLite rendering of the PostgreSQL fragment of the same name (STRICT, TEXT ids).
DROP INDEX IF EXISTS "idx_token_revocations_expires_at";
DROP TABLE "token_revocations";
CREATE TABLE "token_revocation_events" (
    "id" TEXT NOT NULL DEFAULT (gen_random_uuid()),
    "audit_id" TEXT,
    "audit_chain_id" TEXT,
    "user_id" TEXT,
    "issued_before_us" INTEGER NOT NULL,
    "expires_at_unix" INTEGER NOT NULL,
    PRIMARY KEY ("id"),
    CHECK ((CASE WHEN audit_id IS NULL THEN 0 ELSE 1 END + CASE WHEN audit_chain_id IS NULL THEN 0 ELSE 1 END + CASE WHEN user_id IS NULL THEN 0 ELSE 1 END) = 1)
) STRICT;
CREATE INDEX "idx_token_revocation_events_audit_id" ON "token_revocation_events" (audit_id);
CREATE INDEX "idx_token_revocation_events_audit_chain_id" ON "token_revocation_events" (audit_chain_id);
CREATE INDEX "idx_token_revocation_events_user_id" ON "token_revocation_events" (user_id);
CREATE INDEX "idx_token_revocation_events_expires_at" ON "token_revocation_events" (expires_at_unix);

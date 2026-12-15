-- #674: token revocation by event, as upstream keystone's revocation_event. Replaces the token-hash
-- table. Each row sets exactly one key: a token (its own audit id), a chain (the audit id every
-- descendant names as its root) or a user. issued_before_us is the revocation instant: chain and user
-- events cover tokens issued up to it; a token event matches by audit id alone. Rows are pruned once
-- expires_at_unix (revocation + token_ttl + 1800 s) has passed. Nothing is deployed, so no data is
-- carried over. The one-key CHECK is spelled the same on both backends (TestSchemaParity compares it).
DROP INDEX IF EXISTS idx_token_revocations_expires_at;
DROP TABLE "token_revocations";
CREATE TABLE "token_revocation_events" (
    "id" uuid NOT NULL DEFAULT gen_random_uuid(),
    "audit_id" text,
    "audit_chain_id" text,
    "user_id" uuid,
    "issued_before_us" bigint NOT NULL,
    "expires_at_unix" bigint NOT NULL,
    CONSTRAINT "token_revocation_events_pkey" PRIMARY KEY (id),
    CONSTRAINT "token_revocation_events_one_key" CHECK ((CASE WHEN audit_id IS NULL THEN 0 ELSE 1 END + CASE WHEN audit_chain_id IS NULL THEN 0 ELSE 1 END + CASE WHEN user_id IS NULL THEN 0 ELSE 1 END) = 1)
);
CREATE INDEX idx_token_revocation_events_audit_id ON token_revocation_events USING btree (audit_id);
CREATE INDEX idx_token_revocation_events_audit_chain_id ON token_revocation_events USING btree (audit_chain_id);
CREATE INDEX idx_token_revocation_events_user_id ON token_revocation_events USING btree (user_id);
CREATE INDEX idx_token_revocation_events_expires_at ON token_revocation_events USING btree (expires_at_unix);

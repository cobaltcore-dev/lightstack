DROP TABLE "token_revocation_events";
CREATE TABLE "token_revocations" (
    "token_hash" text NOT NULL,
    "expires_at_unix" bigint NOT NULL,
    CONSTRAINT "token_revocations_pkey" PRIMARY KEY (token_hash)
);
CREATE INDEX idx_token_revocations_expires_at ON token_revocations USING btree (expires_at_unix);

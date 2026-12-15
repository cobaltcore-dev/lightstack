DROP TABLE "token_revocation_events";
CREATE TABLE "token_revocations" (
    "token_hash" TEXT NOT NULL,
    "expires_at_unix" INTEGER NOT NULL,
    PRIMARY KEY ("token_hash")
) STRICT;
CREATE INDEX "idx_token_revocations_expires_at" ON "token_revocations" (expires_at_unix);

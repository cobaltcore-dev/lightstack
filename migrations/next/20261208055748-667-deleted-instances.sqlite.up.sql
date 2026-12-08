-- #667: the SQLite rendering of the PostgreSQL fragment of the same name (STRICT, TEXT ids and
-- times, VARCHAR(n) as TEXT with a length CHECK), as the baseline generator renders tables.
CREATE TABLE "deleted_instances" (
    "id" TEXT NOT NULL,
    "project_id" TEXT NOT NULL,
    "name" TEXT NOT NULL CHECK (length("name") <= 255),
    "flavor_name" TEXT CHECK (length("flavor_name") <= 255),
    "vcpus" INTEGER,
    "memory_mb" INTEGER,
    "local_gb" INTEGER,
    "launched_at" TEXT,
    "terminated_at" TEXT NOT NULL,
    PRIMARY KEY ("id")
) STRICT;
CREATE INDEX "idx_deleted_instances_terminated_at" ON "deleted_instances" (terminated_at);
CREATE INDEX "idx_deleted_instances_project_id" ON "deleted_instances" (project_id, id);

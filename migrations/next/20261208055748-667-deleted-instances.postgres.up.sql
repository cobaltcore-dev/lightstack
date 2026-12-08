-- #667: what a deleted instance leaves for the usage reports (os-simple-tenant-usage). Written in
-- the deleting transaction, swept with the action records after nova.instance_action_retention.
-- No foreign key to projects: the usage stays reportable after its project is deleted, as upstream.
-- launched_at/terminated_at are `timestamp`, as instances.launched_at, so both tables compare
-- against the same bound window values.
CREATE TABLE "deleted_instances" (
    "id" uuid NOT NULL,
    "project_id" uuid NOT NULL,
    "name" varchar(255) NOT NULL,
    "flavor_name" varchar(255),
    "vcpus" integer,
    "memory_mb" integer,
    "local_gb" integer,
    "launched_at" timestamp,
    "terminated_at" timestamp NOT NULL,
    CONSTRAINT "deleted_instances_pkey" PRIMARY KEY (id)
);
CREATE INDEX idx_deleted_instances_terminated_at ON deleted_instances USING btree (terminated_at);
CREATE INDEX idx_deleted_instances_project_id ON deleted_instances USING btree (project_id, id);

-- #667 (SPEC-035 User Story 7): a project's deletion leaves the services' resources, as upstream.
-- Drops the 16 foreign keys to projects on service-owned tables and quotas; role_assignments and
-- credentials keep theirs.

ALTER TABLE "instances" DROP CONSTRAINT "instances_project_id_fkey";
ALTER TABLE "server_groups" DROP CONSTRAINT "server_groups_project_id_fkey";
ALTER TABLE "networks" DROP CONSTRAINT "networks_project_id_fkey";
ALTER TABLE "subnets" DROP CONSTRAINT "subnets_project_id_fkey";
ALTER TABLE "ports" DROP CONSTRAINT "ports_project_id_fkey";
ALTER TABLE "routers" DROP CONSTRAINT "routers_project_id_fkey";
ALTER TABLE "floating_ips" DROP CONSTRAINT "floating_ips_project_id_fkey";
ALTER TABLE "port_forwardings" DROP CONSTRAINT "port_forwardings_project_id_fkey";
ALTER TABLE "security_groups" DROP CONSTRAINT "security_groups_project_id_fkey";
ALTER TABLE "subnet_pools" DROP CONSTRAINT "subnet_pools_project_id_fkey";
ALTER TABLE "address_scopes" DROP CONSTRAINT "address_scopes_project_id_fkey";
ALTER TABLE "volumes" DROP CONSTRAINT "volumes_project_id_fkey";
ALTER TABLE "snapshots" DROP CONSTRAINT "snapshots_project_id_fkey";
ALTER TABLE "volume_groups" DROP CONSTRAINT "volume_groups_project_id_fkey";
ALTER TABLE "images" DROP CONSTRAINT "images_project_id_fkey";
ALTER TABLE "quotas" DROP CONSTRAINT "quotas_project_id_fkey";

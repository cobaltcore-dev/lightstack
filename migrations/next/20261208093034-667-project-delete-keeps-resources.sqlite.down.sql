-- lightstack:foreign-keys-off
-- #667: rebuilds the 16 tables with their reference to projects, as the baseline has them. Refused,
-- through PRAGMA foreign_key_check, while a resource of a deleted project exists.


-- instances
CREATE TABLE "instances_rebuilt" (
    "id" TEXT NOT NULL DEFAULT (gen_random_uuid()),
    "name" TEXT NOT NULL CHECK (length("name") <= 255),
    "project_id" TEXT,
    "user_id" TEXT,
    "flavor_id" TEXT,
    "image_id" TEXT,
    "status" TEXT NOT NULL DEFAULT 'BUILD' CHECK (length("status") <= 50),
    "power_state" INTEGER DEFAULT 0,
    "libvirt_domain_id" TEXT CHECK (length("libvirt_domain_id") <= 255),
    "created_at" TEXT DEFAULT (now()),
    "updated_at" TEXT DEFAULT (now()),
    "launched_at" TEXT,
    "terminated_at" TEXT,
    "task_state" TEXT CHECK (length("task_state") <= 50),
    "locked" INTEGER DEFAULT 0,
    "admin_password_hash" TEXT,
    "key_name" TEXT CHECK (length("key_name") <= 255),
    "fault_code" INTEGER,
    "fault_message" TEXT,
    "fault_created" TEXT,
    PRIMARY KEY ("id"),
    FOREIGN KEY (flavor_id) REFERENCES flavors(id),
    FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE,
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE SET NULL
) STRICT;
INSERT INTO "instances_rebuilt" SELECT * FROM "instances";
DROP TABLE "instances";
ALTER TABLE "instances_rebuilt" RENAME TO "instances";
CREATE INDEX "idx_instances_created_at" ON "instances" (created_at DESC);
CREATE INDEX "idx_instances_project_created" ON "instances" (project_id, created_at DESC);
CREATE INDEX "idx_instances_project_id" ON "instances" (project_id);
CREATE INDEX "idx_instances_project_status" ON "instances" (project_id, status);
CREATE INDEX "idx_instances_status" ON "instances" (status);
CREATE INDEX "idx_instances_user_id" ON "instances" (user_id);

-- server_groups
CREATE TABLE "server_groups_rebuilt" (
    "id" TEXT NOT NULL,
    "name" TEXT NOT NULL,
    "policies" TEXT NOT NULL,
    "members" TEXT NOT NULL DEFAULT '[]',
    "project_id" TEXT NOT NULL,
    "created_at" TEXT NOT NULL DEFAULT (now()),
    "updated_at" TEXT NOT NULL DEFAULT (now()),
    "rules" TEXT NOT NULL DEFAULT '{}',
    PRIMARY KEY ("id"),
    FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE
) STRICT;
INSERT INTO "server_groups_rebuilt" SELECT * FROM "server_groups";
DROP TABLE "server_groups";
ALTER TABLE "server_groups_rebuilt" RENAME TO "server_groups";
CREATE INDEX "idx_server_groups_project" ON "server_groups" (project_id);
CREATE INDEX "idx_server_groups_project_id" ON "server_groups" (project_id);

-- networks
CREATE TABLE "networks_rebuilt" (
    "id" TEXT NOT NULL DEFAULT (gen_random_uuid()),
    "name" TEXT NOT NULL CHECK (length("name") <= 255),
    "project_id" TEXT NOT NULL,
    "admin_state_up" INTEGER DEFAULT 1,
    "status" TEXT DEFAULT 'ACTIVE' CHECK (length("status") <= 50),
    "shared" INTEGER DEFAULT 0,
    "mtu" INTEGER DEFAULT 1500,
    "created_at" TEXT DEFAULT (now()),
    "updated_at" TEXT DEFAULT (now()),
    "network_type" TEXT DEFAULT 'flat' CHECK (length("network_type") <= 50),
    "physical_network" TEXT CHECK (length("physical_network") <= 255),
    "external" INTEGER NOT NULL DEFAULT 0,
    "description" TEXT,
    "ct_zone" INTEGER,
    PRIMARY KEY ("id"),
    FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE
) STRICT;
INSERT INTO "networks_rebuilt" SELECT * FROM "networks";
DROP TABLE "networks";
ALTER TABLE "networks_rebuilt" RENAME TO "networks";
CREATE INDEX "idx_networks_created_at" ON "networks" (created_at DESC);
CREATE INDEX "idx_networks_project_id" ON "networks" (project_id);
CREATE INDEX "idx_networks_project_shared" ON "networks" (project_id, shared);
CREATE INDEX "idx_networks_shared" ON "networks" (shared);
CREATE INDEX "idx_networks_status" ON "networks" (status);
CREATE INDEX "idx_networks_type" ON "networks" (network_type);
CREATE UNIQUE INDEX "networks_ct_zone" ON "networks" (ct_zone);

-- subnets
CREATE TABLE "subnets_rebuilt" (
    "id" TEXT NOT NULL DEFAULT (gen_random_uuid()),
    "name" TEXT NOT NULL CHECK (length("name") <= 255),
    "network_id" TEXT,
    "project_id" TEXT,
    "cidr" TEXT NOT NULL CHECK (length("cidr") <= 50),
    "gateway_ip" TEXT CHECK (length("gateway_ip") <= 50),
    "ip_version" INTEGER DEFAULT 4,
    "enable_dhcp" INTEGER DEFAULT 1,
    "dns_nameservers" TEXT,
    "created_at" TEXT DEFAULT (now()),
    "updated_at" TEXT DEFAULT (now()),
    "pools_stored" INTEGER,
    PRIMARY KEY ("id"),
    FOREIGN KEY (network_id) REFERENCES networks(id) ON DELETE CASCADE,
    FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE
) STRICT;
INSERT INTO "subnets_rebuilt" SELECT * FROM "subnets";
DROP TABLE "subnets";
ALTER TABLE "subnets_rebuilt" RENAME TO "subnets";
CREATE INDEX "idx_subnets_created_at" ON "subnets" (created_at DESC);
CREATE INDEX "idx_subnets_network_id" ON "subnets" (network_id);

-- ports
CREATE TABLE "ports_rebuilt" (
    "id" TEXT NOT NULL DEFAULT (gen_random_uuid()),
    "name" TEXT CHECK (length("name") <= 255),
    "network_id" TEXT,
    "project_id" TEXT,
    "device_id" TEXT,
    "device_owner" TEXT CHECK (length("device_owner") <= 255),
    "mac_address" TEXT CHECK (length("mac_address") <= 17),
    "admin_state_up" INTEGER DEFAULT 1,
    "status" TEXT DEFAULT 'DOWN' CHECK (length("status") <= 50),
    "fixed_ips" TEXT,
    "created_at" TEXT DEFAULT (now()),
    "updated_at" TEXT DEFAULT (now()),
    "binding_host_id" TEXT,
    PRIMARY KEY ("id"),
    FOREIGN KEY (network_id) REFERENCES networks(id) ON DELETE CASCADE,
    FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE
) STRICT;
INSERT INTO "ports_rebuilt" SELECT * FROM "ports";
DROP TABLE "ports";
ALTER TABLE "ports_rebuilt" RENAME TO "ports";
CREATE INDEX "idx_ports_created_at" ON "ports" (created_at DESC);
CREATE INDEX "idx_ports_device_id" ON "ports" (device_id);
CREATE INDEX "idx_ports_device_owner" ON "ports" (device_owner);
CREATE INDEX "idx_ports_network_id" ON "ports" (network_id);

-- routers
CREATE TABLE "routers_rebuilt" (
    "id" TEXT NOT NULL DEFAULT (gen_random_uuid()),
    "name" TEXT NOT NULL CHECK (length("name") <= 255),
    "project_id" TEXT NOT NULL,
    "admin_state_up" INTEGER DEFAULT 1,
    "status" TEXT DEFAULT 'ACTIVE' CHECK (length("status") <= 50),
    "external_gateway_info" TEXT,
    "distributed" INTEGER DEFAULT 0,
    "ha" INTEGER DEFAULT 0,
    "created_at" TEXT DEFAULT (now()),
    "updated_at" TEXT DEFAULT (now()),
    PRIMARY KEY ("id"),
    FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE
) STRICT;
INSERT INTO "routers_rebuilt" SELECT * FROM "routers";
DROP TABLE "routers";
ALTER TABLE "routers_rebuilt" RENAME TO "routers";
CREATE INDEX "idx_routers_project_id" ON "routers" (project_id);

-- floating_ips
CREATE TABLE "floating_ips_rebuilt" (
    "id" TEXT NOT NULL DEFAULT (gen_random_uuid()),
    "project_id" TEXT NOT NULL,
    "floating_network_id" TEXT,
    "floating_ip_address" TEXT NOT NULL CHECK (length("floating_ip_address") <= 50),
    "fixed_ip_address" TEXT CHECK (length("fixed_ip_address") <= 50),
    "port_id" TEXT,
    "router_id" TEXT,
    "status" TEXT DEFAULT 'DOWN' CHECK (length("status") <= 50),
    "description" TEXT,
    "created_at" TEXT DEFAULT (now()),
    "updated_at" TEXT DEFAULT (now()),
    PRIMARY KEY ("id"),
    UNIQUE (floating_ip_address),
    FOREIGN KEY (floating_network_id) REFERENCES networks(id) ON DELETE CASCADE,
    FOREIGN KEY (port_id) REFERENCES ports(id) ON DELETE SET NULL,
    FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE,
    FOREIGN KEY (router_id) REFERENCES routers(id) ON DELETE SET NULL
) STRICT;
INSERT INTO "floating_ips_rebuilt" SELECT * FROM "floating_ips";
DROP TABLE "floating_ips";
ALTER TABLE "floating_ips_rebuilt" RENAME TO "floating_ips";
CREATE UNIQUE INDEX "floating_ips_one_per_fixed_ip" ON "floating_ips" (floating_network_id, port_id, fixed_ip_address);
CREATE INDEX "idx_floating_ips_network_id" ON "floating_ips" (floating_network_id);
CREATE INDEX "idx_floating_ips_port_id" ON "floating_ips" (port_id);
CREATE INDEX "idx_floating_ips_project_id" ON "floating_ips" (project_id);
CREATE INDEX "idx_floating_ips_router_id" ON "floating_ips" (router_id);

-- port_forwardings
CREATE TABLE "port_forwardings_rebuilt" (
    "id" TEXT NOT NULL DEFAULT (gen_random_uuid()),
    "project_id" TEXT NOT NULL,
    "floatingip_id" TEXT NOT NULL,
    "internal_port_id" TEXT NOT NULL,
    "internal_ip_address" TEXT NOT NULL CHECK (length("internal_ip_address") <= 50),
    "external_port" INTEGER NOT NULL,
    "internal_port" INTEGER NOT NULL,
    "protocol" TEXT NOT NULL CHECK (length("protocol") <= 10),
    "status" TEXT DEFAULT 'ACTIVE' CHECK (length("status") <= 50),
    "description" TEXT,
    "created_at" TEXT DEFAULT (now()),
    "updated_at" TEXT DEFAULT (now()),
    PRIMARY KEY ("id"),
    UNIQUE (floatingip_id, external_port, protocol),
    FOREIGN KEY (floatingip_id) REFERENCES floating_ips(id) ON DELETE CASCADE,
    FOREIGN KEY (internal_port_id) REFERENCES ports(id) ON DELETE CASCADE,
    FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE,
    CHECK (external_port >= 1 AND external_port <= 65535),
    CHECK (internal_port >= 1 AND internal_port <= 65535),
    CHECK (protocol IN ('tcp', 'udp'))
) STRICT;
INSERT INTO "port_forwardings_rebuilt" SELECT * FROM "port_forwardings";
DROP TABLE "port_forwardings";
ALTER TABLE "port_forwardings_rebuilt" RENAME TO "port_forwardings";
CREATE INDEX "idx_port_forwardings_floatingip_id" ON "port_forwardings" (floatingip_id);
CREATE INDEX "idx_port_forwardings_internal_port_id" ON "port_forwardings" (internal_port_id);
CREATE INDEX "idx_port_forwardings_project_id" ON "port_forwardings" (project_id);

-- security_groups
CREATE TABLE "security_groups_rebuilt" (
    "id" TEXT NOT NULL DEFAULT (gen_random_uuid()),
    "name" TEXT NOT NULL CHECK (length("name") <= 255),
    "project_id" TEXT,
    "description" TEXT,
    "created_at" TEXT DEFAULT (now()),
    "updated_at" TEXT DEFAULT (now()),
    "revision_number" INTEGER NOT NULL DEFAULT 0,
    "stateful" INTEGER NOT NULL DEFAULT 1,
    PRIMARY KEY ("id"),
    FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE
) STRICT;
INSERT INTO "security_groups_rebuilt" SELECT * FROM "security_groups";
DROP TABLE "security_groups";
ALTER TABLE "security_groups_rebuilt" RENAME TO "security_groups";
CREATE INDEX "idx_security_groups_project_name" ON "security_groups" (project_id, name);
CREATE UNIQUE INDEX "security_groups_one_default" ON "security_groups" (project_id) WHERE (name = 'default');

-- subnet_pools
CREATE TABLE "subnet_pools_rebuilt" (
    "id" TEXT NOT NULL DEFAULT (gen_random_uuid()),
    "project_id" TEXT NOT NULL,
    "name" TEXT NOT NULL CHECK (length("name") <= 255),
    "prefixes" TEXT NOT NULL,
    "min_prefixlen" INTEGER NOT NULL DEFAULT 8,
    "max_prefixlen" INTEGER NOT NULL DEFAULT 32,
    "default_prefixlen" INTEGER,
    "shared" INTEGER NOT NULL DEFAULT 0,
    "is_default" INTEGER NOT NULL DEFAULT 0,
    "ip_version" INTEGER NOT NULL DEFAULT 4,
    "created_at" TEXT DEFAULT (now()),
    "updated_at" TEXT DEFAULT (now()),
    "description" TEXT,
    PRIMARY KEY ("id"),
    FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE
) STRICT;
INSERT INTO "subnet_pools_rebuilt" SELECT * FROM "subnet_pools";
DROP TABLE "subnet_pools";
ALTER TABLE "subnet_pools_rebuilt" RENAME TO "subnet_pools";
CREATE INDEX "idx_subnet_pools_is_default" ON "subnet_pools" (is_default) WHERE (is_default = true);
CREATE INDEX "idx_subnet_pools_project_id" ON "subnet_pools" (project_id);
CREATE INDEX "idx_subnet_pools_shared" ON "subnet_pools" (shared) WHERE (shared = true);

-- address_scopes
CREATE TABLE "address_scopes_rebuilt" (
    "id" TEXT NOT NULL DEFAULT (gen_random_uuid()),
    "project_id" TEXT NOT NULL,
    "name" TEXT NOT NULL CHECK (length("name") <= 255),
    "ip_version" INTEGER NOT NULL,
    "shared" INTEGER NOT NULL DEFAULT 0,
    "created_at" TEXT DEFAULT (now()),
    "updated_at" TEXT DEFAULT (now()),
    PRIMARY KEY ("id"),
    FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE
) STRICT;
INSERT INTO "address_scopes_rebuilt" SELECT * FROM "address_scopes";
DROP TABLE "address_scopes";
ALTER TABLE "address_scopes_rebuilt" RENAME TO "address_scopes";
CREATE INDEX "idx_address_scopes_ip_version" ON "address_scopes" (ip_version);
CREATE INDEX "idx_address_scopes_project_id" ON "address_scopes" (project_id);

-- volumes
CREATE TABLE "volumes_rebuilt" (
    "id" TEXT NOT NULL DEFAULT (gen_random_uuid()),
    "name" TEXT CHECK (length("name") <= 255),
    "project_id" TEXT NOT NULL,
    "user_id" TEXT,
    "size_gb" INTEGER NOT NULL,
    "status" TEXT NOT NULL DEFAULT 'creating' CHECK (length("status") <= 50),
    "bootable" INTEGER DEFAULT 0,
    "attached_to_instance_id" TEXT,
    "rbd_pool" TEXT CHECK (length("rbd_pool") <= 255),
    "rbd_image" TEXT CHECK (length("rbd_image") <= 255),
    "created_at" TEXT DEFAULT (now()),
    "updated_at" TEXT DEFAULT (now()),
    "description" TEXT,
    "volume_type" TEXT CHECK (length("volume_type") <= 255),
    "source_image_id" TEXT,
    "reserved_by" TEXT,
    "reserved_owner" TEXT,
    PRIMARY KEY ("id"),
    FOREIGN KEY (attached_to_instance_id) REFERENCES instances(id) ON DELETE SET NULL,
    FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE,
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE SET NULL
) STRICT;
INSERT INTO "volumes_rebuilt" SELECT * FROM "volumes";
DROP TABLE "volumes";
ALTER TABLE "volumes_rebuilt" RENAME TO "volumes";
CREATE INDEX "idx_volumes_attached_to" ON "volumes" (attached_to_instance_id);
CREATE INDEX "idx_volumes_created_at" ON "volumes" (created_at DESC);
CREATE INDEX "idx_volumes_project_created" ON "volumes" (project_id, created_at DESC);
CREATE INDEX "idx_volumes_project_id" ON "volumes" (project_id);
CREATE INDEX "idx_volumes_project_status" ON "volumes" (project_id, status);
CREATE INDEX "idx_volumes_source_image_id" ON "volumes" (source_image_id);
CREATE INDEX "idx_volumes_status" ON "volumes" (status);

-- snapshots
CREATE TABLE "snapshots_rebuilt" (
    "id" TEXT NOT NULL DEFAULT (gen_random_uuid()),
    "name" TEXT CHECK (length("name") <= 255),
    "volume_id" TEXT,
    "project_id" TEXT,
    "size_gb" INTEGER NOT NULL,
    "status" TEXT NOT NULL DEFAULT 'creating' CHECK (length("status") <= 50),
    "created_at" TEXT DEFAULT (now()),
    "description" TEXT,
    "reserved_by" TEXT,
    "reserved_owner" TEXT,
    PRIMARY KEY ("id"),
    FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE,
    FOREIGN KEY (volume_id) REFERENCES volumes(id) ON DELETE CASCADE
) STRICT;
INSERT INTO "snapshots_rebuilt" SELECT * FROM "snapshots";
DROP TABLE "snapshots";
ALTER TABLE "snapshots_rebuilt" RENAME TO "snapshots";
CREATE INDEX "idx_snapshots_project_id" ON "snapshots" (project_id);
CREATE INDEX "idx_snapshots_volume_id" ON "snapshots" (volume_id);

-- volume_groups
CREATE TABLE "volume_groups_rebuilt" (
    "id" TEXT NOT NULL DEFAULT (gen_random_uuid()),
    "project_id" TEXT NOT NULL,
    "name" TEXT CHECK (length("name") <= 255),
    "description" TEXT,
    "status" TEXT NOT NULL DEFAULT 'creating' CHECK (length("status") <= 50),
    "group_type" TEXT NOT NULL CHECK (length("group_type") <= 50),
    "created_at" TEXT DEFAULT (now()),
    "updated_at" TEXT DEFAULT (now()),
    PRIMARY KEY ("id"),
    FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE
) STRICT;
INSERT INTO "volume_groups_rebuilt" SELECT * FROM "volume_groups";
DROP TABLE "volume_groups";
ALTER TABLE "volume_groups_rebuilt" RENAME TO "volume_groups";
CREATE INDEX "idx_volume_groups_project_id" ON "volume_groups" (project_id);
CREATE INDEX "idx_volume_groups_status" ON "volume_groups" (status);

-- images
CREATE TABLE "images_rebuilt" (
    "id" TEXT NOT NULL DEFAULT (gen_random_uuid()),
    "name" TEXT NOT NULL CHECK (length("name") <= 255),
    "project_id" TEXT,
    "status" TEXT NOT NULL DEFAULT 'queued' CHECK (length("status") <= 50),
    "visibility" TEXT DEFAULT 'private' CHECK (length("visibility") <= 50),
    "size_bytes" INTEGER,
    "disk_format" TEXT CHECK (length("disk_format") <= 50),
    "container_format" TEXT CHECK (length("container_format") <= 50),
    "min_disk_gb" INTEGER DEFAULT 0,
    "min_ram_mb" INTEGER DEFAULT 0,
    "checksum" TEXT CHECK (length("checksum") <= 255),
    "rbd_pool" TEXT CHECK (length("rbd_pool") <= 255),
    "rbd_image" TEXT CHECK (length("rbd_image") <= 255),
    "created_at" TEXT DEFAULT (now()),
    "updated_at" TEXT DEFAULT (now()),
    "cached_at" TEXT,
    "properties" TEXT DEFAULT '{}',
    PRIMARY KEY ("id"),
    FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE SET NULL
) STRICT;
INSERT INTO "images_rebuilt" SELECT * FROM "images";
DROP TABLE "images";
ALTER TABLE "images_rebuilt" RENAME TO "images";
CREATE INDEX "idx_images_cached_at" ON "images" (cached_at) WHERE (cached_at IS NOT NULL);
CREATE INDEX "idx_images_created_at" ON "images" (created_at DESC);
CREATE INDEX "idx_images_project_id" ON "images" (project_id);
CREATE INDEX "idx_images_project_visibility" ON "images" (project_id, visibility);
CREATE INDEX "idx_images_status" ON "images" (status);
CREATE INDEX "idx_images_visibility" ON "images" (visibility);

-- quotas
CREATE TABLE "quotas_rebuilt" (
    "id" TEXT NOT NULL DEFAULT (gen_random_uuid()),
    "project_id" TEXT NOT NULL,
    "resource" TEXT NOT NULL CHECK (length("resource") <= 50),
    "hard_limit" INTEGER NOT NULL,
    "created_at" TEXT DEFAULT (now()),
    "updated_at" TEXT DEFAULT (now()),
    PRIMARY KEY ("id"),
    UNIQUE (project_id, resource),
    FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE
) STRICT;
INSERT INTO "quotas_rebuilt" SELECT * FROM "quotas";
DROP TABLE "quotas";
ALTER TABLE "quotas_rebuilt" RENAME TO "quotas";
CREATE INDEX "idx_quotas_project" ON "quotas" (project_id);
CREATE INDEX "idx_quotas_resource" ON "quotas" (resource);

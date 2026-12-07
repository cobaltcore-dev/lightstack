# Lightstack Docker Compose Deployment with KVM Support

This deployment configuration runs Lightstack in a Docker container with access to the host's KVM/libvirt for real virtualization.

## Prerequisites

1. **Linux host** with Ubuntu 24.04/22.04 or Debian 12
2. **KVM and libvirt** installed and running:
   ```bash
   sudo apt install qemu-kvm libvirt-daemon-system libvirt-clients bridge-utils
   sudo systemctl enable --now libvirtd
   ```
3. **Docker and Docker Compose** installed
4. **A database**: PostgreSQL 18 on the host, or a SQLite file under the state root — one node only,
   nothing to install
5. **Storage base directory** — subdirs are auto-created by Lightstack on startup (SPEC-011 / #510);
   this is needed only if Lightstack runs as a non-root user that cannot create `/var/lib/lightstack`:
   ```bash
   sudo install -d -o "$USER" -g "$USER" -m 755 /var/lib/lightstack
   ```
6. **Configuration file** at `/opt/lightstack/config/lightstack.yaml`

## Configuration

Create `/opt/lightstack/config/lightstack.yaml`:

```yaml
# Node-local state root: image bases, volumes, instance overlays, cloud-init ISOs,
# DHCP state and console tokens. Absolute; libvirtd opens the paths Lightstack
# writes into the domain XML, so this is also where the host keeps guest disks.
state_path: "/var/lib/lightstack"

database:
  url: "postgres://lightstack:YOUR_PASSWORD@localhost:5432/lightstack?sslmode=disable"
  # Or a SQLite file in the state root, for one node (neutron.vxlan_enabled must stay false):
  # url: "sqlite:///var/lib/lightstack/db/lightstack.db"
  max_connections: 20

keystone:
  host: "0.0.0.0"
  port: 35357
  # Generate per deployment: `openssl rand -base64 32`. A well-known default
  # (including this comment's old placeholder) is refused at startup.
  jwt_secret: "PASTE-OUTPUT-OF-openssl-rand-base64-32"
  token_ttl: 24h
  # The bootstrap admin account's password — also generate per deployment
  # (`openssl rand -base64 24`); the shipped `secret` default is public and
  # refused at startup.
  admin_user: admin
  admin_password: "PASTE-OUTPUT-OF-openssl-rand-base64-24"

nova:
  host: "0.0.0.0"
  port: 8774
  libvirt_mode: real
  libvirt_uri: "qemu:///system"
  # No graphical console in this deployment: it runs no console proxy (see Architecture).
  console_enabled: false

neutron:
  host: "0.0.0.0"
  port: 9696
  networking_mode: iptables
  external_bridge: "br-ext"
  vxlan_enabled: false

cinder:
  host: "0.0.0.0"
  port: 8776
  storage_mode: local

glance:
  host: "0.0.0.0"
  port: 9292
  storage_mode: local

metadata:
  host: "0.0.0.0"
  port: 8775

compute:
  node_id: "compute-node-1"
  node_name: "YOUR_HOSTNAME"
  tunnel_ip: "YOUR_HOST_IP"
```

## Database Setup

**SQLite**: nothing to set up. Lightstack creates `<state_path>/db/lightstack.db` on its first start
(the directory `0750`, the file `0600`) and migrates it.

**PostgreSQL**: create the database and user:

```bash
sudo -u postgres psql << EOF
CREATE DATABASE lightstack;
CREATE USER lightstack WITH ENCRYPTED PASSWORD 'YOUR_PASSWORD';
GRANT ALL PRIVILEGES ON DATABASE lightstack TO lightstack;
ALTER DATABASE lightstack OWNER TO lightstack;
EOF
```

## Build and Deploy

1. **Build the Lightstack image**:
   ```bash
   cd /path/to/lightstack
   docker compose -f deployments/docker-compose-kvm.yml build
   ```

2. **Start lightstack**:
   ```bash
   docker compose -f deployments/docker-compose-kvm.yml up -d
   ```

   Three variables in the environment of `docker compose` change what the stack uses; unset, it uses
   the paths above and the config's database:
   - `LIGHTSTACK_STATE_PATH` — the host's state root, mounted at the same path. Set it to the
     config's `state_path` when that is not `/var/lib/lightstack`.
   - `LIGHTSTACK_CONFIG_DIR` — the directory holding `lightstack.yaml`, instead of
     `/opt/lightstack/config`.
   - `LIGHTSTACK_DB_URL` — overrides the config's `database.url`, for example
     `sqlite:///var/lib/lightstack/db/lightstack.db`.

3. **Check logs**:
   ```bash
   docker logs lightstack -f
   ```

4. **Verify services**:
   ```bash
   curl http://localhost:35357/v3
   ```

## Architecture

This deployment uses:

- **Host networking** (`network_mode: host`): Allows Lightstack to bind directly to host ports
- **Privileged mode**: Required for network namespace operations
- **Libvirt socket mount**: the directory `/var/run/libvirt`, not the socket file — a bind of the file keeps its inode, so a libvirtd that re-creates its socket would stay unreachable until the container restarts
- **State root** (`state_path`, default `/var/lib/lightstack`): mounted whole, at the same path inside and out. libvirtd on the host opens the paths Lightstack writes into each domain's XML — disks, config-drive ISOs, and the VNC socket the host's QEMU creates in `console-sockets/` even though no console proxy runs here, so without the mount no guest could start. Lightstack makes that directory QEMU's at startup. A SQLite database lives in `db/`, so it outlives the container too.
- **Config mount**: `/opt/lightstack/config` (read-only), or `LIGHTSTACK_CONFIG_DIR`
- **Host network namespaces** (`/run/netns:/run/netns:rshared`): shared both ways, so the router and DHCP
  namespaces Lightstack makes are the host's and they, and the traffic through them, outlive the container
  (SPEC-033 FR-036). The host's `/run` must be a shared mount, as systemd makes it. Docker creates a
  missing `/run/netns`; Podman refuses one, so create it first: `sudo mkdir -p /run/netns`.
- **Kernel modules** (`/lib/modules`, read-only): Lightstack runs `modprobe br_netfilter` at start
  (FR-046); readiness fails, naming `bridge-netfilter`, while the bridge netfilter settings do not hold.
- **No graphical console**: no console proxy runs here, so the config sets `nova.console_enabled: false` and console requests are answered `400 Unavailable console type novnc` instead of with a link that leads nowhere. The serial log (`openstack console log show`) still works. For noVNC, deploy with the Helm chart (`charts/lightstack`) or `scripts/deploy-turnkey.sh` / `scripts/deploy-single-node.sh`, which run the proxy.

## Why Not Pure Docker Compose?

The standard `docker-compose.yml` runs Lightstack in a container without libvirt access, suitable for:
- Development with stub mode
- Testing without real VMs
- macOS/Windows development

This `docker-compose-kvm.yml` is specifically for:
- Production deployment with real VMs
- Single-node KVM deployment
- Linux hosts with KVM support

## Troubleshooting

### Libvirt Permission Denied

If you see "permission denied" for libvirt socket:

```bash
# Add docker user to libvirt group
sudo usermod -a -G libvirt $(whoami)

# Or run container with user that has libvirt access
# Modify docker-compose-kvm.yml:
# user: "1000:libvirt"
```

### Database Connection Issues

Check PostgreSQL is listening on localhost:

```bash
ss -tulpn | grep 5432
```

Verify connection from container:

```bash
docker exec lightstack psql -h localhost -U lightstack -d lightstack -c "SELECT version();"
```

### Services Not Starting

Check all prerequisites are met:

```bash
# Check libvirt
systemctl status libvirtd

# Check PostgreSQL
systemctl status postgresql

# Check storage directories
ls -la /var/lib/lightstack/
```

## Stopping and Cleanup

```bash
# Stop lightstack
docker compose -f deployments/docker-compose-kvm.yml down

# Remove image
docker rmi deployments-lightstack

# Clean storage (CAUTION: Deletes all VMs, volumes, images, and a SQLite database)
sudo rm -rf /var/lib/lightstack/*
```

## See Also

- [Single-Node Deployment Guide](../docs/SINGLE_NODE_DEPLOYMENT.md) - Automated deployment script
- [Scaling Guide](../docs/SCALING.md) - Multi-node production deployment
- [Configuration Reference](../docs/CONFIGURATION.md) - Complete configuration options

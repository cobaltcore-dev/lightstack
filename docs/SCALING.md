# Scaling Lightstack: Multi-Node Evaluation

**Last Updated**: December 21, 2026

This guide describes a reference topology for evaluating multiple Lightstack nodes.
Single-node real mode has host validation; multi-node guest networking and failover
remain gated on [issue #52](https://github.com/cobaltcore-dev/lightstack/issues/52).
See [the chart's validation scope](../charts/lightstack/README.md). These examples do
not establish production readiness, VM live migration, network-node failover, or a
supported VM capacity. Start with [SINGLE_NODE_DEPLOYMENT](SINGLE_NODE_DEPLOYMENT.md).
Adding API or database replicas does not move existing guests or their disks.

## Architecture Overview

Use separate load-balancer hosts, Lightstack hosts, a PostgreSQL writer endpoint, and
the selected storage services. A Lightstack process runs all APIs and dials local
libvirt; this recipe has no separate API-only controller switch. Every host running
`nova.libvirt_mode: real`, including controllers, needs KVM/libvirt and local state.

| Example role | Address | Responsibilities |
|---|---|---|
| Load balancer | 192.168.10.10 (VIP) | API listeners; separate hosts from Lightstack |
| controller1 | 192.168.10.11, tunnel 192.168.20.11 | Lightstack, KVM, selected network node |
| controller2 | 192.168.10.12, tunnel 192.168.20.12 | Lightstack and KVM |
| compute1 | 192.168.10.21, tunnel 192.168.20.21 | Lightstack and KVM |
| PostgreSQL | db-writer.example.com:5432 | Externally provisioned PostgreSQL 19 writer endpoint |
| Ceph / RGW | Site-specific | RBD volumes and separately provisioned S3 image bucket |

Assign management and tunnel addresses and verify routing and hostname resolution.
All nodes need the same database, JWT secret, API release and `neutron.network_node`.
Give each host a unique stable `LIGHTSTACK_NODE_NAME`, compute UUID and tunnel IP.

One node holds every router and network's DHCP namespace. Its uplink must reach the
external network; route or allow the floating range to that node. Do not advertise it
from another node or load balancer. See
[the floating-IP requirements](../charts/lightstack/README.md#floating-ips-real-mode).

## Infrastructure Prerequisites

Provision and validate the database and storage independently before Lightstack:

- A PostgreSQL 19 database owned by the application/migration role. See
  [INSTALLATION](INSTALLATION.md) for PostgreSQL and PGDG setup on Ubuntu/Debian.
  Follow your database provider's tested HA procedure and expose the writable primary.
  A two-member etcd cluster loses quorum when either member fails; a Patroni design
  needs a fault-tolerant DCS, such as three members. Install Python tooling in a venv.
- An initialized Ceph RBD `volumes` pool, matching client libraries and a working
  config/keyring on each host. The native client opens librados' default identity;
  copying `ceph.client.lightstack.keyring` alone does not select that identity.
  Verify access with the same config and identity that the process will use.
- For `glance.storage_mode: s3`, a separately provisioned RGW/S3 endpoint, existing
  `images` bucket and credentials for reading/writing/deleting its objects. RBD pools
  do not create RGW or an S3 bucket. Glance's RBD mode is unimplemented.
- KVM, libvirt, qemu-img, dnsmasq, iptables, iproute2 and genisoimage on every real-mode
  host. Follow the single-node guide's host preparation, synchronize clocks, and
  configure forwarding and bridge netfilter.
- VXLAN UDP 4789 and node-to-node Neutron TCP 9696 on tunnel addresses, plus the
  database/storage endpoints. Signed node calls use the shared JWT secret. Select an
  overlay MTU that fits the underlay.

Lightstack creates per-network VXLAN devices. A separate hard-coded `vxlan-tunnel`
device does not configure its networks.

## Build and Configure Each Lightstack Host

The default `make build` does not include native Ceph support. For the Ceph Quincy
client path, build on Linux with matching development libraries:

```bash
sudo apt install -y gcc pkg-config librados-dev librbd-dev
mkdir -p bin
CGO_ENABLED=1 go build -tags ceph,quincy -o bin/lightstack ./cmd/lightstack
CGO_ENABLED=0 go build -o bin/lightstack-migrate ./cmd/lightstack-migrate
```

Use a pinned checkout and matching builds on all hosts. For another Ceph release,
select its go-ceph tag and libraries; `quincy` does not suit every installed release.
The native CI job uses `ceph,quincy`.

Create private `/opt/lightstack/config/lightstack.yaml`. Replace example secrets and
endpoints. This is controller1's config; change its compute UUID/tunnel IP per host:

```yaml
state_path: /var/lib/lightstack
api_version: actual
database:
  url: "postgres://lightstack:REPLACE_DB_PASSWORD@db-writer.example.com:5432/lightstack?sslmode=verify-full"
keystone:
  port: 35357
  jwt_secret: "REPLACE_WITH_ONE_SHARED_RANDOM_SECRET"
  admin_user: admin
  admin_password: "REPLACE_ADMIN_PASSWORD"
  token_ttl: 24h
nova:
  port: 8774
  libvirt_mode: real
  libvirt_uri: "qemu:///system"
  console_enabled: false
neutron:
  port: 9696
  networking_mode: iptables
  iptables_enabled: true
  vxlan_enabled: true
  network_node: controller1
  vni_range_start: 1000
  vni_range_end: 10000
  vxlan_mtu: 1450
cinder:
  port: 8776
  storage_mode: rbd
  ceph_pool: volumes
  ceph_conf: /etc/ceph/ceph.conf
glance:
  port: 9292
  storage_mode: s3
  s3_bucket: images
  s3_region: us-east-1
  s3_endpoint: "https://rgw.example.com"
metadata:
  bind_address: "0.0.0.0:8775"
compute:
  node_id: "b1e0fdca-6247-4b07-8919-4e3583f92a66"
  tunnel_ip: "192.168.20.11"
  vxlan_port: 4789
  heartbeat_interval: 30s
```

Install the database CA for `sslmode=verify-full` and URL-encode the password. For an
RGW private CA, set `glance.s3_ca_bundle` to its PEM bundle and retain verification.
RBD Cinder does not make Nova's local instance overlays shared or add live migration.
Multi-node noVNC is unavailable; `console_enabled: false` prevents invalid URLs.

Create root-owned mode-0600 `/etc/lightstack/s3.env` for the SDK credentials:

```text
AWS_ACCESS_KEY_ID=REPLACE_ACCESS_KEY
AWS_SECRET_ACCESS_KEY=REPLACE_SECRET_KEY
```

Protect the config, prepare local state, and run migrations once with all API writers
stopped, from the pinned checkout:

```bash
sudo install -d -o root -g root -m 0755 /var/lib/lightstack
sudo chmod 0600 /opt/lightstack/config/lightstack.yaml /etc/lightstack/s3.env
sudo /opt/lightstack/bin/lightstack-migrate up \
  --config /opt/lightstack/config/lightstack.yaml \
  --migrations /opt/lightstack/migrations
```

QEMU runs under the user configured by libvirt, which is usually unprivileged on
Ubuntu. It must traverse the state root to reach guest disks and console sockets.
Lightstack prepares the guest directories for that user; keep the parent traversable
and protect the config and credential files separately with mode 0600.

Install `/etc/systemd/system/lightstack.service` with a different node name per host:

```ini
[Unit]
Description=Lightstack OpenStack Services
Wants=network-online.target
After=network-online.target libvirtd.service

[Service]
Type=simple
User=root
WorkingDirectory=/opt/lightstack
Environment=LIGHTSTACK_NODE_NAME=controller1
Environment=LIGHTSTACK_ENDPOINT_HOST=lightstack-api.example.com
Environment=LIGHTSTACK_ENDPOINT_SCHEME=https
EnvironmentFile=/etc/lightstack/s3.env
ExecStart=/opt/lightstack/bin/lightstack --config /opt/lightstack/config/lightstack.yaml
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now lightstack.service
curl --fail http://localhost:35357/readyz
```

## API Load Balancing and TLS

Use separate load-balancer hosts: Lightstack binds its API ports on all interfaces,
so HAProxy on a controller's same service port conflicts with it. Provision VIP/failover
with your tested load-balancer procedure. Enable nonlocal binding if a standby must
bind a VIP it does not currently own.

Route each API port to the same port on selected nodes. Readiness is exposed only on
the Keystone listener, port 35357. For every API backend, check `/readyz` on that node's
35357 port; `/readyz` on the other listeners returns 401 or 404. Monitor connectivity
to the target API port separately. Configure TLS and the same advertised DNS name/ports
on every node. Routing everything on 443 to Keystone does not route the other APIs.

This HAProxy fragment handles Keystone only. Configure catalog ports 8774, 8776, 9292,
9696 and Placement 8778 before using the cloud, retaining the Keystone check port:

```text
frontend keystone_tls
    bind :35357 ssl crt /etc/ssl/lightstack/lightstack.pem
    mode http
    default_backend keystone_api

backend keystone_api
    mode http
    balance roundrobin
    option httpchk GET /readyz
    http-check expect status 200
    server controller1 192.168.10.11:35357 check
    server controller2 192.168.10.12:35357 check
```

For a Nova backend, the traffic port is 8774 and the health-check port stays 35357:

```text
backend nova_api
    mode http
    balance roundrobin
    option httpchk GET /readyz
    http-check expect status 200
    server controller1 192.168.10.11:8774 check port 35357
    server controller2 192.168.10.12:8774 check port 35357
```

Use a certificate trusted by clients and proxy timeouts suitable for synchronous VM
operations. Validate the full HAProxy config before reload. Deploy Horizon separately
using [HORIZON_DEPLOYMENT](HORIZON_DEPLOYMENT.md); API nodes do not serve a dashboard.

## Operations

### Health Checks

Check each node's `/readyz`, database writer, Ceph/RGW access and journal logs. The
process has no Prometheus `/metrics` endpoint; use host/database/storage exporters
and health monitoring as described in [OPERATIONS](OPERATIONS.md).

### Adding a Node

Prepare KVM/networking, install the pinned build and private config, assign a unique
stable node name/compute UUID/tunnel IP and start the service. Registry registration
happens at startup; there is no separate manual registration command. Verify the
`compute_nodes` registry and intended guest/network workflow before adding it to the
API pool. Do not rename a node to repair heartbeats: storage/port bindings use its name.

### Backup and Disaster Recovery

Use [OPERATIONS](OPERATIONS.md#backup-and-recovery). For external PostgreSQL, replace
its `docker exec ... pg_dump` producer with `pg_dump` against the writer endpoint using
private `.pgpass`/`PGPASSFILE` credentials. Preserve `set -euo pipefail`, temporary
output, gzip validation and publication before pruning. Do not replace an existing
crontab with a single backup entry.

Dumps do not contain VM disks. Quiesce guests and coordinate the database backup with
node-local state, RBD snapshots and S3 backups. Snapshots name individual RBD images,
not pools. On a prepared Ceph administration host, snapshot each image explicitly:

```bash
set -euo pipefail
SNAPSHOT_NAME="daily-$(date +%Y%m%d-%H%M%S)"
IMAGE_LIST=$(sudo rbd ls --pool volumes)
while IFS= read -r image; do
  if [ -n "$image" ]; then
    sudo rbd snap create "volumes/$image@$SNAPSHOT_NAME"
  fi
done <<< "$IMAGE_LIST"
```

Inspect/roll back a selected image with consumers stopped and the snapshot matching
the database/storage recovery point:

```bash
VOLUME_IMAGE=volume-REPLACE_VOLUME_UUID
SNAPSHOT_NAME=REPLACE_SNAPSHOT_NAME
sudo rbd snap ls "volumes/$VOLUME_IMAGE"
sudo rbd snap rollback "volumes/$VOLUME_IMAGE@$SNAPSHOT_NAME"
```

An image loop is not an atomic pool-wide snapshot. Snapshots in the same cluster do
not provide an independent disaster-recovery copy.

### Failover Testing

On disposable infrastructure, independently test database primary loss, load-balancer
loss, API process loss and network-node loss. Observe existing guests/cross-node traffic
rather than only API liveness. Record recovery steps/data loss. API/DB failover does
not prove guest migration or network-node failover; resolve these limits before production.

## Further Reading

- [Chart deployment and validation scope](../charts/lightstack/README.md)
- [Single-node host testing](specs/009-single-node-real-mode/HOST-TESTING.md)
- [Operations and recovery](OPERATIONS.md)
- [Upgrading](UPGRADING.md)

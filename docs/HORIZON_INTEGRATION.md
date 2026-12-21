# lightstack-Horizon Integration Guide

**Date**: December 21, 2026
**Version**: Lightstack Unreleased (post-v0.6.1); APIs: 2026.2 Hibiscus or 2026.1 Gazpacho via `api_version`; bundled Horizon: Flamingo 2025.2
**Status**: ⚠️ The Horizon dashboard is **usable for resource management**; the remaining open UI gap is domain switching (F18) — see the [Horizon Compatibility Report](compatibility/HORIZON_COMPATIBILITY_REPORT.md)

## Executive Summary

Lightstack serves the APIs OpenStack Horizon (Flamingo 2025.2) consumes, and Horizon renders against it without modifications, patches or workarounds. **The dashboard is usable for resource management**: creating a network with a subnet, creating a volume and launching an instance all work from the UI, verified in stub and real mode (#532, #533). The noVNC console works in real mode (#534, SPEC-021) — it is absent from the stub compose stacks, which ship no console proxy. Standalone port create in real mode (F10) and router gateways (F11) were fixed by SPEC-024/#546 (Horizon re-pass outstanding); the remaining open UI gap is domain switching (F18). See the [Horizon Compatibility Report](compatibility/HORIZON_COMPATIBILITY_REPORT.md) (findings F1–F18).

### Key Features

- **Historical coverage**: the Flamingo-era [blueprint.md](blueprint.md) estimated ~335 functional operations against its 330-operation baseline; current API releases are validated separately
- ✅ **JWT-based authentication** with service catalog
- ✅ **Multi-tenant isolation** enforced at database level
- ✅ **Microversion support** (Nova 2.1-2.90, Cinder 3.0-3.71)
- ✅ **Zero modifications required** in Horizon
- ✅ **Deployment guide** for evaluation and proof-of-concept use; configure real secrets before exposing services

---

## Authentication Flow

### Complete JWT Process

**User Login → Keystone → JWT Token → Service Catalog → API Calls with Token**

#### Step 1: Authentication Request

```http
POST http://10.2.199.101:35357/v3/auth/tokens
Content-Type: application/json

{
  "auth": {
    "identity": {
      "methods": ["password"],
      "password": {
        "user": {
          "name": "admin",
          "domain": {"name": "Default"},
          "password": "secret"
        }
      }
    },
    "scope": {
      "project": {
        "name": "default",
        "domain": {"name": "Default"}
      }
    }
  }
}
```

#### Step 2: Lightstack Internal Processing

From `internal/keystone/auth.go`:

1. **Fetch Domain ID** from domain name
2. **Query User** from database (WHERE name AND domain_id)
3. **Verify Password** with bcrypt
4. **Fetch Roles** for user in project
5. **Generate JWT** with HMAC-SHA256 signature
6. **Build Service Catalog** from database

#### Step 3: Response with Token

```http
HTTP/1.1 201 Created
X-Subject-Token: eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9...
Content-Type: application/json

{
  "token": {
    "user": {"id": "uuid", "name": "admin"},
    "project": {"id": "uuid", "name": "default"},
    "roles": [{"name": "admin"}, {"name": "member"}],
    "catalog": [
      {"type": "compute", "endpoints": [{"url": "http://10.2.199.101:8774/v2.1/PROJECT_ID"}]},
      {"type": "network", "endpoints": [{"url": "http://10.2.199.101:9696/v2.0"}]},
      {"type": "volumev3", "endpoints": [{"url": "http://10.2.199.101:8776/v3/PROJECT_ID"}]},
      {"type": "image", "endpoints": [{"url": "http://10.2.199.101:9292/v2"}]}
    ],
    "expires_at": "2026-03-18T10:00:00Z"
  }
}
```

#### Step 4: Subsequent API Calls

```http
GET http://10.2.199.101:8774/v2.1/PROJECT_ID/servers/detail
X-Auth-Token: eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9...
```

**Middleware Processing**:
1. Extract X-Auth-Token header
2. Validate JWT signature
3. Check expiration
4. Extract project_id from claims
5. **ALL database queries auto-filter by project_id**

---

## API Compatibility

### Endpoint Coverage

| Service | Raw routes (incl. aliases/discovery) |
|---------|-----------|
| **Keystone** (Identity) | 66 |
| **Nova** (Compute) | 74 |
| **Neutron** (Network) | 100 |
| **Cinder** (Block Storage) | 116 |
| **Glance** (Image) | 38 |
| **Total** | **394** |

> This Flamingo-era count estimated ~335 functional operations against the 330-operation baseline —
> see [blueprint.md](blueprint.md) (the counting authority; its table explains
> the per-service deductions for discovery routes and aliases) and
> [API_COVERAGE_REPORT.md](API_COVERAGE_REPORT.md) for the earlier, superseded count.

### Microversions

**Nova**: 2.1 - 2.90 (auto-negotiated)
**Cinder**: 3.0 - 3.71 (auto-negotiated)
**Glance**: v2.0 (stable)
**Neutron**: v2.0 (stable)

---

## Dashboard Features

### Project Dashboard

#### Instance Panel
- Create/delete/start/stop/reboot instances
- Attach/detach volumes
- Associate/disassociate floating IPs
- Access noVNC console
- Create snapshots

**API Endpoints**: `/v2.1/servers`, `/v2.1/servers/{id}/action`, `/v2.1/servers/{id}/os-volume_attachments`

#### Volume Panel
- Create/delete/extend volumes
- Create snapshots
- Attach to instances

**API Endpoints**: `/v3/volumes`, `/v3/volumes/{id}/action`, `/v3/snapshots`

#### Network Panel
- Create networks/subnets
- Create routers
- Manage security groups
- Allocate floating IPs

**API Endpoints**: `/v2.0/networks`, `/v2.0/routers`, `/v2.0/security-groups`, `/v2.0/floatingips`

#### Image Panel
- Upload images
- Create from snapshots
- Share images with projects

**API Endpoints**: `/v2/images`, `/v2/images/{id}/file`, `/v2/images/{id}/members`

### Admin Dashboard

#### Hypervisors Panel
- View hypervisor statistics
- Monitor compute node status

**API Endpoints**: `/v2.1/os-hypervisors/detail`, `/v2.1/os-hypervisors/statistics`

#### Flavors Panel
- Create/delete flavors
- Manage extra specs

**API Endpoints**: `/v2.1/flavors`, `/v2.1/flavors/{id}/os-extra_specs`

#### Projects/Quotas Panel
- Manage projects
- Set quotas (Nova, Cinder, Neutron)

**API Endpoints**: `/v3/projects`, `/v2.1/os-quota-sets/{id}`, `/v2.0/quotas/{id}`

### Identity Dashboard

#### Users Panel
- Create/delete users
- Assign roles

**API Endpoints**: `/v3/users`, `/v3/role_assignments`

#### Groups Panel
- Manage groups
- Add/remove users

**API Endpoints**: `/v3/groups`, `/v3/groups/{id}/users`

---

## Deployment Configuration

### Docker Compose

All services use **host networking** (`network_mode: host`) for KVM and namespace access.

**File**: create `deployments/docker-compose-turnkey.yml` (the shipped KVM stack is
`deployments/docker-compose-kvm.yml`; this example adds Horizon and memcached to it)

```yaml
services:
  memcached:
    image: memcached:1.6-alpine
    network_mode: host
    command: memcached -m 64 -l 0.0.0.0  # Listen on all interfaces

  lightstack:
    image: lightstack:latest
    privileged: true  # Required for network namespaces
    network_mode: host
    volumes:
      - /var/run/libvirt:/var/run/libvirt   # the socket's directory: survives a re-created socket
      - /var/lib/lightstack:/var/lib/lightstack   # state root (state_path), same path on both sides
      - /opt/lightstack/config:/opt/lightstack/config:ro
      # The host's network namespaces, shared both ways: the router and DHCP namespaces outlive the
      # container (SPEC-033 FR-036). The host's /run must be a shared mount, as systemd makes it.
      - /run/netns:/run/netns:rshared
      - /lib/modules:/lib/modules:ro   # for modprobe br_netfilter at start (FR-046)

  horizon:
    image: quay.io/openstack.kolla/horizon:2025.2-ubuntu-noble
    network_mode: host
    volumes:
      - ./horizon-config/config.json:/var/lib/kolla/config_files/config.json:ro
      - /opt/lightstack/config/horizon-config/local_settings:/var/lib/kolla/config_files/local_settings:ro
```

### Lightstack Configuration

**File**: `/opt/lightstack/config/lightstack.yaml`

```yaml
database:
  url: "postgres://lightstack:PASSWORD@localhost:5432/lightstack?sslmode=disable"

keystone:
  port: 35357
  jwt_secret: "CHANGE-ME-IN-PRODUCTION"  # MUST change
  token_ttl: 24h

nova:
  port: 8774
  libvirt_mode: real  # real for KVM, stub for development
  libvirt_uri: "qemu:///system"
  console_proxy_base_url: "http://10.2.199.101:6080"   # origin only, no path

neutron:
  port: 9696
  networking_mode: iptables  # iptables for real, stub for development

cinder:
  port: 8776
  storage_mode: local  # stub, local, rbd, or local,rbd

glance:
  port: 9292
  storage_mode: local  # stub, local, s3, or local,s3 (rbd is an unimplemented placeholder)
```

### Horizon Configuration

**File**: `/opt/lightstack/config/horizon-config/local_settings`

```python
# OpenStack Keystone
OPENSTACK_HOST = "10.2.199.101"  # Use HOST_IP not localhost
OPENSTACK_KEYSTONE_URL = "http://%s:35357/v3" % OPENSTACK_HOST

# Memcached
CACHES = {
    'default': {
        'BACKEND': 'django.core.cache.backends.memcached.PyMemcacheCache',
        'LOCATION': '10.2.199.101:11211',  # Use HOST_IP not localhost
    }
}

# Session
SESSION_ENGINE = 'django.contrib.sessions.backends.cache'
SESSION_COOKIE_AGE = 86400  # 24 hours (matches token TTL)

# noVNC Console (CONSOLE_TYPE only -- Horizon has no console-proxy setting; the URL comes
# from Nova's response)
# 'VNC', not 'novnc': Horizon's CONSOLES keys are AUTO/VNC/SPICE/RDP/SERIAL/MKS,
# so 'novnc' raises KeyError and the Console tab reports "unavailable" without ever
# calling Nova (SPEC-021 / #534).
CONSOLE_TYPE = 'VNC'

# API Versions
OPENSTACK_API_VERSIONS = {
    "identity": 3,
    "volume": 3,
}
```

### Network Bridge

**File**: `/etc/netplan/01-lightstack-bridge.yaml`

```yaml
network:
  version: 2
  renderer: networkd
  ethernets:
    ens19:
      dhcp4: no
  bridges:
    br-ext:
      interfaces: [ens19]
      addresses: [10.2.199.101/24]
      routes:
        - to: default
          via: 10.2.199.254
      nameservers:
        addresses: [8.8.8.8]
```

---

## Troubleshooting

### Authentication Issues

**Problem**: "Invalid credentials" on login

**Solutions**:
1. Verify default credentials: `admin` / `secret` / `Default`
2. Check user exists: `sudo -u postgres psql lightstack -c "SELECT name FROM users;"`
3. Verify JWT secret consistency in config

**Problem**: Token validation fails (401 errors)

**Solutions**:
1. Check JWT secret matches across all Lightstack instances
2. Verify token not expired (24h TTL)
3. Restart Lightstack if JWT secret changed

### Service Catalog Issues

**Problem**: "Service not found in catalog"

**Solutions**:
1. Verify endpoints use HOST_IP not localhost:
```bash
sudo -u postgres psql lightstack -c "UPDATE endpoints SET url = REPLACE(url, 'http://localhost:', 'http://10.2.199.101:');"
```
2. Restart Lightstack after endpoint changes

### Networking Issues

**Problem**: Cannot create networks/VMs

**Solutions**:
1. Verify real mode: `grep libvirt_mode /opt/lightstack/config/lightstack.yaml`
2. Check privileged mode: `docker inspect lightstack | jq '.[].HostConfig.Privileged'`
3. Check that a libvirt socket is mounted: `docker exec lightstack ls -l /var/run/libvirt/` lists
   `virtqemud-sock` with the modular daemons or `libvirt-sock` with `libvirtd`
4. Verify namespaces: `docker exec lightstack ip netns list`

**Problem**: VMs have no network connectivity

**Solutions**:
1. Check bridge exists: `ip link show br-ext`
2. Verify IP forwarding: `sysctl net.ipv4.ip_forward` (should be 1)
3. Check iptables rules in router namespace

### Horizon Issues

**Problem**: "Service Unavailable" (502/503)

**Solutions**:
1. Check Horizon status: `docker logs lightstack-horizon`
2. Verify Memcached running: `nc -zv 10.2.199.101 11211`
3. Restart Horizon: `docker compose restart horizon`

**Problem**: "All servers seem to be down" (Memcached error)

**Solutions**:
1. Verify Memcached listens on 0.0.0.0: `docker exec lightstack-memcached netstat -ln | grep 11211`
2. Fix command: `memcached -m 64 -l 0.0.0.0` (not 127.0.0.1)
3. Check Horizon config uses HOST_IP not localhost

**Problem**: noVNC console doesn't load

**Solutions**:
1. Verify noVNC running: `nc -zv 10.2.199.101 6080`
2. Check console URL: `grep console_proxy_base_url /opt/lightstack/config/lightstack.yaml`
3. Verify a token was issued: `lightstack console-tokens list` (Horizon has no proxy setting
   of its own — Lightstack returns the complete console URL, Horizon just iframes it)

---

## Testing

### Manual Testing

**Authentication**:
```bash
curl -X POST http://10.2.199.101:35357/v3/auth/tokens \
  -H "Content-Type: application/json" \
  -d '{"auth": {...}}' | jq '.token.catalog'
```

**OpenStack CLI**:
```bash
source ~/.lightstack-env
openstack token issue
openstack server list
openstack network list
```

**Horizon Dashboard**:
1. Login: http://10.2.199.101/dashboard (admin/secret/Default)
2. Create network: Project → Network → Networks → Create
3. Launch instance: Project → Compute → Instances → Launch
4. Access console: Click instance → Console tab

### Contract Tests

```bash
cd /root/lightstack
go test ./test/contract/... -v -count=1
```

**Test Categories**:
- `keystone/auth_test.go`: Authentication
- `nova/server_test.go`: Instance lifecycle
- `neutron/network_test.go`: Network CRUD
- `cinder/volume_test.go`: Volume operations
- `glance/image_test.go`: Image upload/download

---

## Conclusion

Lightstack serves the API surface OpenStack Horizon consumes: endpoints, authentication flows and response formats follow the OpenStack specifications, and Horizon needs no modifications to talk to it. Since #532 and #533 the dashboard is usable for resource management as well; the remaining UI gaps are listed in the [Horizon Compatibility Report](compatibility/HORIZON_COMPATIBILITY_REPORT.md) (findings F1–F18).

**Key Strengths**:
- Complete endpoint coverage (~335 functional operations vs the 330-endpoint baseline, [blueprint.md](blueprint.md))
- The counts above are historical; current validation runs the contract suite for both `api_version` values
- JWT authentication with service catalog
- Multi-tenant project isolation
- Microversion support
- Real KVM hypervisor integration
- Real network namespace creation

**Production Considerations**:
- Change JWT secret from default
- Update admin credentials
- Configure SSL/TLS
- Adjust database pool for load
- Implement PostgreSQL backup strategy

For support:
- Repository: https://github.com/cobaltcore-dev/lightstack
- Documentation: /docs/
- Issues: https://github.com/cobaltcore-dev/lightstack/issues

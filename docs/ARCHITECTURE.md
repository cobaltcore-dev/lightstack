# Lightstack Architecture

**📚 Complete Documentation**: See **[INDEX.md](INDEX.md)** for full documentation index with learning paths.


## Design Philosophy

Lightstack is built on three core principles:

1. **API Compatibility First**: 100% OpenStack API compatibility to work seamlessly with Horizon and OpenStack CLI/SDK
2. **Synchronous Operations**: No async state machines - operations complete before API returns
3. **Fail-Fast Design**: External calls have explicit bounds and propagate dependency failures

## System Architecture

### High-Level Overview

```
┌─────────────────────────────────────────────────────────────┐
│                    lightstack Process                       │
├─────────────────────────────────────────────────────────────┤
│  ┌────────────┐  ┌────────────┐  ┌────────────┐             │
│  │  Keystone  │  │    Nova    │  │  Neutron   │             │
│  │   :35357   │  │   :8774    │  │   :9696    │             │
│  └────────────┘  └────────────┘  └────────────┘             │
│  ┌────────────┐  ┌────────────┐  ┌────────────┐             │
│  │   Cinder   │  │   Glance   │  │ Placement  │             │
│  │   :8776    │  │   :9292    │  │   :8778    │             │
│  └────────────┘  └────────────┘  └────────────┘             │
│  ┌────────────┐                                             │
│  │  Metadata  │   EC2-compatible, no auth                   │
│  │   :8775    │                                             │
│  └────────────┘                                             │
│                                                             │
│  ┌──────────────────────────────────────────────────────┐   │
│  │  Common Layer                                        │   │
│  │   - Database Connection Pool                         │   │
│  │   - JWT Auth Service                                 │   │
│  │   - Middleware (Auth, Logging, CORS)                 │   │
│  └──────────────────────────────────────────────────────┘   │
└─────────────────────────────────────────────────────────────┘
```

## Component Architecture

### 1. Keystone (Identity Service)

**Responsibilities:**
- User authentication (password-based)
- JWT token generation and validation
- Service catalog generation
- User/project/role management

**Technology:**
- JWT credentials with database-backed revocation events
- bcrypt password hashing
- PostgreSQL for user/project storage

**Key Design Decisions:**
- **JWT over Fernet**: HMAC-signed tokens; nodes share the JWT secret and rotation invalidates existing tokens
- **Revocation events**: Validation reads the shared database; tokens also expire naturally based on TTL
- **Middleware-based auth**: All services share the same auth middleware

### 2. Nova (Compute Service)

**Responsibilities:**
- VM lifecycle management (create, delete, reboot, stop)
- Flavor management
- Hypervisor abstraction
- Microversion negotiation

**Technology:**
- `github.com/digitalocean/go-libvirt` - Pure Go libvirt bindings
- Direct libvirt socket communication (no CGO)
- XML-based VM definitions

**Key Design Decisions:**
- **Synchronous VM creation**: `DomainDefineXML()` + `DomainCreate()` in single API call
- **No async state machine**: VM status transitions happen immediately
- **Hypervisor mocking**: Fake hypervisor stats for Horizon compatibility

### 3. Neutron (Network Service)

**Responsibilities:**
- Virtual network management
- Subnet/CIDR allocation
- Port attachment to VMs
- Security groups (iptables-based)
- DHCP management (dnsmasq)

**Technology:**
- `github.com/vishvananda/netlink` - Linux networking
- `iptables-restore` and `ip6tables-restore`, through a command runner bounded at one second per
  command - the port firewall and the routers' NAT
- `ip` and `ip netns` (iproute2), through the same command runner - the routers' namespaces and the
  networks' DHCP namespaces

**Key Design Decisions:**
- **Isolation**: one Linux bridge per network in the root namespace (libvirt must reach the guests'
  TAPs there); every port firewalled on the node it is bound to; every router in a `qrouter-<id>`
  namespace and each network's DHCP in a `qdhcp-<network>` namespace, all on one network node
  (SPEC-033). Legacy per-project namespaces (`light-ns-<project>`) are only reclaimed by
  `lightstack cleanup`
- **VXLAN overlay (opt-in)**: Multi-node deployments use VXLAN tunnels (`neutron.vxlan_enabled`, see [VXLAN_IMPLEMENTATION.md](VXLAN_IMPLEMENTATION.md)); single-node deployment uses bridges only
- **iptables security groups**: Simple, proven, no eBPF complexity in v1
- **dnsmasq for DHCP**: Standard, well-tested DHCP server

### 4. Cinder (Block Storage Service)

**Responsibilities:**
- Volume lifecycle management
- Volume attachment to VMs
- Snapshot management
- Volume types

**Technology:**
- `github.com/ceph/go-ceph` - Ceph RBD integration
- Direct RBD operations (create, delete, snapshot)

**Key Design Decisions:**
- **Multiple backends**: `stub`, `local`, `rbd`, or `local,rbd` (local plus Ceph RBD)
- **Bounded native RBD calls**: Connection setup has a 1-second timeout; monitor and OSD operations have 10-second timeouts
- **Synchronous operations**: Volume creation completes before API returns

### 5. Glance (Image Service)

**Responsibilities:**
- Image metadata management
- Image upload/download
- Image storage (local filesystem or S3-compatible object storage, e.g. Ceph RGW)
- Public/private image visibility

**Technology:**
- S3-compatible object storage (AWS SDK) and local filesystem backends
- Streaming uploads/downloads

**Key Design Decisions:**
- **Local and S3 backends**: Images are stored on the local filesystem or in an S3-compatible object store (Ceph RGW, MinIO); `rbd`/`local,rbd` are accepted config values but the RBD operations are unimplemented placeholders
- **Metadata in PostgreSQL**: Fast queries, storage backend only for image data
- **Streaming transfers**: No full image buffering in memory

## Data Flow

### VM Creation Flow

```
1. User: openstack server create --flavor m1.small --image cirros test-vm
                    ↓
2. Nova API: POST /v2.1/servers
                    ↓
3. Validate the JWT signature/expiry, revocation events and project/domain liveness
                    ↓
4. Query PostgreSQL: Fetch flavor, image metadata
                    ↓
5. Query Neutron: Create ports, get network config
                    ↓
6. Generate libvirt XML with RBD backing
                    ↓
7. libvirt.DomainDefineXML() + DomainCreate()
                    ↓
8. Insert instance into PostgreSQL
                    ↓
9. Return HTTP 202 with instance details
```

### Authentication Flow

```
1. User: curl -X POST /v3/auth/tokens (with credentials)
                    ↓
2. Keystone: Validate username/password against PostgreSQL
                    ↓
3. bcrypt.CompareHashAndPassword()
                    ↓
4. If scoped: Fetch project and roles from PostgreSQL
                    ↓
5. Generate JWT token (HS256 signature)
                    ↓
6. Build service catalog dynamically
                    ↓
7. Return token in X-Subject-Token header + body
```

### Rate Limiting Architecture

Rate limiting is **designed but not yet implemented**. [ADR-002](adr/ADR-002-rate-limiting-architecture.md) is Accepted and specifies two-tier rate limiting as Gin middleware, and a `rate_limiting` block exists in `lightstack.yaml`, but no middleware code ships yet — the config block is currently dead config with no effect. The design:

```
  REQUEST
    |
    v
  Authenticated?
   / \
 NO   YES
  |     |
  v     v
 IP-based         Project-based
 rate.Limiter     rate.Limiter
 (auth endpoints) (all other endpoints)
  |                |
  v                v
 sync.Map          sync.Map
 [IP -> limiter]   [project_id -> limiter]
  |                |
  +-- evict stale entries every 10 min
  +-- cap: 10,000 entries max
  +-- overflow: allow traffic (degrade open)
```

**Key Design Decisions (per ADR-002, planned):**
- **Two-tier, not per-endpoint**: IP-based for unauthenticated auth endpoints (`POST /v3/auth/tokens`), project-based for all authenticated endpoints
- **In-process, not Redis**: Single-binary architecture avoids external dependencies
- **Degrade open**: When entry cap (10K) is exceeded, new IPs/projects are allowed through rather than blocked
- **Configurable**: Enable/disable and adjust rates via `rate_limiting` block in `lightstack.yaml` — dead config until the middleware is implemented

### Dependency Injection Pattern

Services receive their database through constructors rather than importing a global variable
(see [ADR-001](adr/ADR-001-database-dependency-injection.md) and
[ADR-003](adr/ADR-003-pluggable-database-backend.md)):

```
  main.go
    |
    +-- database.Open(ctx, url, opts) -> db database.DB   (defer db.Close())
    +-- database.MigrateUp(url, migrationsPath)
    |
    +-- health.DatabaseCheck(db)
    +-- keystone.BootstrapAdmin(ctx, db, cfg.Keystone)
    +-- keystone.NewAuthService(db, jwtSecret, ttl)
    +-- keystone.NewService(db, authService)
    +-- nova.NewService(db, libvirtURI, mode, cache)
    +-- neutron.NewService(db, mode, cache)
    +-- neutron.NewVXLANCoordinator(db, vxlanManager, nodeRegistry, ...)
    +-- compute.NewNodeRegistry(db, nodeID, tunnelIP, heartbeat)
    +-- cinder.NewService(db, mode, cephPool, cephConf, nodeName)
    |     +-- SweepInterruptedReservations(ctx)   (before the listeners open)
    +-- glance.NewService(db, mode, cephPool, cephConf, s3opts, cache)
    +-- metadata.NewService(db, bindAddr)
```

**Key Design Decisions:**
- **One contract, two backends**: `database.DB` is an interface over the method set the code calls
  on pgx — `Query`, `QueryRow`, `Exec`, `Begin` — with a PostgreSQL implementation (pgxpool,
  unchanged) and a SQLite implementation (`modernc.org/sqlite`, pure Go). The URL's scheme picks one
  at startup; services never ask which.
- **Same database, all services**: DI is for testability and explicit dependencies, not service isolation
- **WithTx()**: Transaction helper takes the database: `WithTx(ctx, db, fn)`
- **Helpers**: Package-level functions that query take the database as a parameter; the cleanup
  job opens and closes one of its own

### Database Backends

| | PostgreSQL | SQLite |
|---|---|---|
| `database.url` | `postgres://…` | `sqlite:///absolute/path/lightstack.db` |
| Deployment | single or multi-node | single node (VXLAN refused) |
| Driver | pgx / pgxpool | `modernc.org/sqlite` through `database/sql` |
| Concurrency | row and advisory locks | one writer; transactions begin `IMMEDIATE`, 5 s busy wait |
| SQL | as written | translated on the way in (casts, `= ANY`, `FOR UPDATE`, …) |

Callers write PostgreSQL syntax once; `internal/database`'s package documentation lists what both
backends run, and `TestSQLConstructs` fails the build on anything else. Ids, timestamps, JSON and
lists are text on SQLite, bound and scanned through the same Go types as on PostgreSQL.

**Migrations**: one `migrations/` folder serves both. Each backend reads it through a view —
`.postgres`/`.sqlite` files are used by that backend only and replace the plain file of their
number. Both start at the baseline, `001`, and each release adds at most one migration,
`NNN_v<release>`. A schema change is a fragment in `migrations/next/`: the view assembles the
fragments into the open release migration, and cutting a release freezes them. Every migration
records its checksum in `applied_migrations`, so a database that applied an earlier state of a
migration is refused ([migrations/README.md](../migrations/README.md)). `TestSchemaParity`
compares the two schemas.

**No transaction around external work**: volume and snapshot creates reserve their row
(`creating`, under the node's name), create the backing store outside any transaction, then
finalise. Each running process heartbeats its reservations' owner record. A node sets the
reservations left behind to `error` at its startup, and by a periodic pass once their owner has
stopped heartbeating; as upstream Cinder does, it leaves their backing for the delete of the
errored volume or snapshot. On SQLite, where
one transaction holds the whole file, this is what keeps an image copy from stopping every
project's writes.

### Request Lifecycle

Full request path through Lightstack middleware stack:

```
  Client
    |
    v
  Gin Router (port-specific: 35357, 8774, 9696, etc.)
    |
    v
  CORS Middleware (configurable origins)
    |
    v
  Auth Middleware (JWT validation, extracts user/project/roles)
    |     (skipped for: metadata service, version endpoints)
    v
  Handler (service method on struct with injected pool)
    |
    v
  svc.pool.Query(ctx, ...) -> PostgreSQL or SQLite
    |
    v
  Response (structured error format via common.SendError on failure)
```

## Database Schema

### Core Tables

- **users**: User credentials and metadata
- **projects**: Project (tenant) metadata
- **roles**: Role definitions (admin, member, reader)
- **role_assignments**: User-project-role mappings
- **instances**: VM instances
- **flavors**: VM flavor definitions
- **networks**: Virtual networks
- **subnets**: IP subnets
- **ports**: Network ports (attached to VMs)
- **volumes**: Cinder volumes
- **images**: Glance image metadata

### Indexes

Key indexes for performance:
- `instances(project_id)` - Fast per-project filtering
- `ports(device_id)` - Fast port lookup by VM
- `role_assignments(user_id, project_id)` - Fast role checks

## Security

### Authentication

- **Password hashing**: bcrypt (cost factor 10)
- **Token signing**: HS256 (HMAC-SHA256)
- **Token TTL**: 24 hours default (configurable)

### Authorization

- **Middleware-based**: All protected endpoints check X-Auth-Token
- **Role-based access**: RequireRole() middleware for privileged ops
- **Project scoping**: Automatic filtering by project_id from token

### Network Security

- **Namespace isolation**: Projects cannot see each other's networks
- **Security groups**: Per-VM iptables rules
- **Default deny**: All traffic blocked unless explicitly allowed

## Performance Characteristics

### Target Metrics

- **API latency**: < 10ms for read operations
- **VM creation**: < 2 seconds (depends on libvirt)
- **Volume creation**: Synchronous; latency depends on the backend, with native RBD monitor/OSD calls bounded at 10 seconds
- **Token validation**: local signature verification plus shared database revocation and scope-liveness checks

### Connection Pooling

- **PostgreSQL**: 20 connections binary default (the shipped config sets 50)
- **libvirt**: Connection pooling with max 10 connections
- **Ceph**: Connection per operation (stateless)

### Concurrency

- **Goroutines per request**: Each HTTP request runs in separate goroutine
- **Database queries**: All queries use context for cancellation
- **Netlink operations**: Mutex per namespace to prevent races

## Deployment Models

### Single-Node (v1)

```
┌────────────────────────────────┐
│       lightstack Host          │
│                                │
│  ┌──────────────────────────┐ │
│  │  lightstack Binary       │ │
│  │  (All services)          │ │
│  └──────────────────────────┘ │
│                                │
│  ┌──────────────────────────┐ │
│  │  PostgreSQL              │ │
│  └──────────────────────────┘ │
│                                │
│  ┌──────────────────────────┐ │
│  │  libvirt + KVM           │ │
│  └──────────────────────────┘ │
└────────────────────────────────┘
          ↓
    Ceph Cluster
```

### Multi-Node (VXLAN overlay, opt-in; HA control plane future)

```
┌─────────────────┐  ┌─────────────────┐  ┌─────────────────┐
│  Control Node   │  │  Compute Node 1 │  │  Compute Node 2 │
│                 │  │                 │  │                 │
│  - Keystone     │  │  - Nova         │  │  - Nova         │
│  - Nova API     │  │  - libvirt      │  │  - libvirt      │
│  - Neutron API  │  │  - Neutron      │  │  - Neutron      │
│  - Cinder API   │  │  - VXLAN        │  │  - VXLAN        │
│  - Glance API   │  │                 │  │                 │
│  - PostgreSQL   │  │                 │  │                 │
└─────────────────┘  └─────────────────┘  └─────────────────┘
          ↓                  ↓                    ↓
                      Ceph Cluster
```

## Observability (Future)

### Metrics (Prometheus)

- API request latency (p50, p95, p99)
- Database connection pool stats
- libvirt operation latency
- Ceph operation latency
- Active VMs/volumes/networks count

### Logging (Structured JSON)

```json
{
  "timestamp": "2024-03-06T12:34:56Z",
  "level": "info",
  "service": "nova",
  "method": "POST",
  "path": "/v2.1/servers",
  "status": 202,
  "duration_ms": 1842,
  "user_id": "abc123",
  "project_id": "def456"
}
```

### Tracing (OpenTelemetry)

- Distributed traces across services
- Span per database query
- Span per libvirt/Ceph operation

## Failure Modes

### PostgreSQL Down

- **Impact**: All API operations fail
- **Response**: HTTP 503 Service Unavailable
- **Mitigation**: Database replication in production

### Ceph Down

- **Impact**: Volume/image operations fail
- **Response**: Native RBD connection setup is bounded at 1 second; monitor/OSD operations at 10 seconds. Failed initialization leaves RBD unavailable until restart
- **Mitigation**: Ceph cluster redundancy

### libvirt Down

- **Impact**: VM operations fail
- **Response**: HTTP 503
- **Mitigation**: Multi-node deployment with live migration

## Future Enhancements

### v2.0 (Multi-node)

- Live migration
- eBPF security groups (kernel-space filtering — experimental, see [EBPF_STATUS.md](EBPF_STATUS.md))

### v3.0 (Production)

- High availability (multi-master)
- Heat (orchestration)
- Swift (object storage)
- Ceilometer (telemetry)
- Multi-region support

## References

- [OpenStack API Reference](https://docs.openstack.org/api-ref/)
- [Keystone v3 API](https://docs.openstack.org/api-ref/identity/v3/)
- [Nova v2.1 API](https://docs.openstack.org/api-ref/compute/)
- [Neutron v2.0 API](https://docs.openstack.org/api-ref/network/v2/)

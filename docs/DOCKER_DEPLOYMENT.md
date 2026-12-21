# Docker Deployment Guide

Complete guide for deploying Lightstack using Docker and Docker Compose.

---

## Table of Contents

- [Overview](#overview)
- [Prerequisites](#prerequisites)
- [Docker Compose Deployment](#docker-compose-deployment)
- [Architecture](#architecture)
- [Configuration](#configuration)
- [Management](#management)
- [Troubleshooting](#troubleshooting)
- [Advanced Topics](#advanced-topics)

---

## Overview

Lightstack provides a Docker Compose deployment that includes:

- **lightstack service** - All OpenStack APIs in one container
- **PostgreSQL** - Persistent database storage
- **Health checks** - Automatic service monitoring
- **Volume persistence** - Data survives container restarts
- **Multi-architecture** - Works on ARM64 (Apple Silicon) and AMD64 (Intel/AMD)

---

## Prerequisites

### Required Software

**Docker Desktop (Recommended):**
- macOS: [Install Docker Desktop](https://docs.docker.com/desktop/install/mac-install/)
- Windows: [Install Docker Desktop](https://docs.docker.com/desktop/install/windows-install/)
- Linux: [Install Docker Engine](https://docs.docker.com/engine/install/)

**Minimum versions:**
- Docker Engine 20.10+
- Docker Compose V2 (included in Docker Desktop)

**Verify installation:**
```bash
docker --version
docker compose version
```

### System Requirements

**Minimum:**
- CPU: 2 cores
- RAM: 4GB
- Disk: 10GB free space

**Recommended:**
- CPU: 4+ cores
- RAM: 8GB+
- Disk: 50GB+ free space

---

## Docker Compose Deployment

### Step 1: Clone Repository

```bash
git clone https://github.com/cobaltcore-dev/lightstack.git
cd lightstack
```

### Step 2: Review Configuration

**File:** `deployments/docker-compose.yml`

```yaml
services:
  postgres:
    image: postgres:19.0-alpine
    container_name: lightstack-postgres
    environment:
      POSTGRES_DB: ${POSTGRES_DB:-lightstack}
      POSTGRES_USER: ${POSTGRES_USER:-lightstack}
      POSTGRES_PASSWORD: ${POSTGRES_PASSWORD:-secret}
    volumes:
      - postgres_data:/var/lib/postgresql
    ports:
      - "5432:5432"
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U ${POSTGRES_USER:-lightstack}"]
      interval: 5s
      timeout: 5s
      retries: 5

  lightstack:
    build:
      context: ..
      dockerfile: build/package/Dockerfile
    container_name: lightstack
    depends_on:
      postgres:
        condition: service_healthy
    ports:
      - "35357:35357"   # Keystone (identity)
      - "8774:8774"     # Nova (compute)
      - "9696:9696"     # Neutron (network)
      - "8776:8776"     # Cinder (volumes)
      - "9292:9292"     # Glance (images)
      - "8775:8775"     # Metadata service
    environment:
      LIGHTSTACK_DB_URL: "postgres://${POSTGRES_USER:-lightstack}:${POSTGRES_PASSWORD:-secret}@postgres:5432/${POSTGRES_DB:-lightstack}?sslmode=disable"
      LIGHTSTACK_JWT_SECRET: "${LIGHTSTACK_JWT_SECRET:-change-me-in-production}"
      LIGHTSTACK_ENDPOINT_HOST: "localhost"
      LIGHTSTACK_METADATA_TRUST_INSTANCE_HEADER: "true"   # test stack only
    healthcheck:
      test: ["CMD-SHELL", "curl -f http://localhost:35357/v3 || exit 1"]
      interval: 10s
      timeout: 5s
      retries: 3
    restart: unless-stopped

volumes:
  postgres_data:
```

### Step 3: Start Services

```bash
docker compose -f deployments/docker-compose.yml up -d
```

**Expected output:**
```
[+] Running 3/3
 ✔ Container lightstack-postgres       Started (healthy)
 ✔ Container lightstack                Started (healthy)
```

#### Alternative: SQLite backend (no PostgreSQL)

The default `docker-compose.yml` runs PostgreSQL. To run Lightstack on a single SQLite file instead — no PostgreSQL container — use the SQLite variant:

```bash
docker compose -f deployments/docker-compose-sqlite.yml up -d
```

It drops the `postgres` service and sets `LIGHTSTACK_DB_URL=sqlite:///var/lib/lightstack/db/lightstack.db`. The whole node-local state root `/var/lib/lightstack` lives on the named volume `lightstack_state` — the SQLite database (and its `-wal`/`-shm` sidecar files) under `db/`, plus the local Glance images and Cinder volumes the stack writes in local mode — so active records and their backing persist together across `down`/`up`. The backend is chosen by the URL scheme alone — no other change is needed. SQLite needs working POSIX file locks, so keep the state root on a **local filesystem**: a Docker named volume is local by default; do not back it with NFS or CephFS, whose locking can corrupt the database.

### Step 4: Verify Deployment

```bash
# Check service status
docker compose -f deployments/docker-compose.yml ps
```

**Expected output:**
```
NAME                  IMAGE                    COMMAND                  SERVICE     STATUS
lightstack            lightstack               "/bin/sh -c '/app/li…"   lightstack  Up (healthy)
lightstack-postgres   postgres:19.0-alpine     "docker-entrypoint.s…"   postgres    Up (healthy)
```

```bash
# Check logs
docker compose -f deployments/docker-compose.yml logs lightstack --tail=20
```

**Expected healthy logs** (illustrative — the binary logs plain-text startup lines
plus zerolog JSON for request logs; look for the migration run and the per-service
listener lines, with no repeated errors or restarts):
```
Running database migrations...
Database connection established (pool: max=50, min=2)
  - Keystone:              http://localhost:35357
  - Nova:                  http://localhost:8774
  - Neutron:               http://localhost:9696
  - Cinder:                http://localhost:8776
  - Glance:                http://localhost:9292
  - Placement:             http://localhost:8778
```

### Step 5: Test APIs

```bash
# Test Keystone
curl http://localhost:35357/v3

# Test Nova
curl http://localhost:8774/v2.1

# Test Neutron
curl http://localhost:9696/v2.0
```

All should return JSON with version information.

---

## Architecture

### Container Layout

```
┌─────────────────────────────────────────────────┐
│  Docker Host (macOS/Linux/Windows)             │
├─────────────────────────────────────────────────┤
│                                                  │
│  ┌───────────────────────────────────────┐     │
│  │  lightstack Container                         │     │
│  │  ┌──────────────────────────────────┐ │     │
│  │  │  lightstack Binary (ARM64 or AMD64)     │ │     │
│  │  │  - Keystone :35357                │ │     │
│  │  │  - Nova :8774                    │ │     │
│  │  │  - Neutron :9696                 │ │     │
│  │  │  - Cinder :8776                  │ │     │
│  │  │  - Glance :9292                  │ │     │
│  │  │  - Metadata :8775                │ │     │
│  │  └──────────────────────────────────┘ │     │
│  └───────────────┬───────────────────────┘     │
│                  │                              │
│  ┌───────────────┴───────────────────────┐     │
│  │  lightstack-postgres Container                │     │
│  │  ┌──────────────────────────────────┐ │     │
│  │  │  PostgreSQL 19                  │ │     │
│  │  │  Database: lightstack            │ │     │
│  │  │  Volume: postgres_data           │ │     │
│  │  └──────────────────────────────────┘ │     │
│  └───────────────────────────────────────┘     │
│                                                  │
└─────────────────────────────────────────────────┘
```

### Network Flow

```
Client (OpenStack CLI)
    ↓
http://localhost:35357/v3 (Keystone)
    ↓
lightstack Container :35357
    ↓
Authentication & Token Generation
    ↓
PostgreSQL Container :5432
    ↓
User/Project Verification
```

### Volume Persistence

```
Docker Volume: postgres_data
    ↓
Mounted at: /var/lib/postgresql (in postgres container)
    ↓
Contains:
    - All database files
    - Users, projects, roles
    - VMs, networks, volumes metadata
    - Survives container restarts
```

> PostgreSQL 19 stores data under a versioned directory such as `19/docker/` beneath
> the mounted `/var/lib/postgresql` root. It cannot open a data directory initialized by
> an older PostgreSQL major version. Back up before changing the image or volume layout.
>
> The Lightstack migration squash also requires a fresh application database. A pre-squash
> dump cannot initialize the current build; restore it only with the matching earlier build
> if reverting. Follow [UPGRADING.md](UPGRADING.md) rather than blindly restoring an old dump
> after an image update. For same-version recovery, use the
> [backup/restore procedure](OPERATIONS.md#backup-and-recovery).

---

## Configuration

### Environment Variables

Override defaults by editing `deployments/docker-compose.yml`. The binary reads these environment variables:

```yaml
lightstack:
  environment:
    # Database (connection string — the binary does not read separate
    # DB_USER/DB_PASSWORD/DB_NAME variables)
    LIGHTSTACK_DB_URL: "postgres://lightstack:secret@postgres:5432/lightstack?sslmode=disable"

    # JWT Secret (CHANGE IN PRODUCTION!)
    LIGHTSTACK_JWT_SECRET: "your-secret-key-here"

    # Host/scheme used in advertised service-catalog endpoint URLs
    LIGHTSTACK_ENDPOINT_HOST: "localhost"
    LIGHTSTACK_ENDPOINT_SCHEME: "http"

    # Test stacks only: trust X-Instance-ID from any caller. Never where real
    # guests reach the metadata service.
    LIGHTSTACK_METADATA_TRUST_INSTANCE_HEADER: "true"
```

Caching is configured only through the `cache:` block in `lightstack.yaml`; there is no
environment variable for it, and the bundled compose stack starts no cache container.

Other supported variables include `LIGHTSTACK_METADATA_TRUST_INSTANCE_HEADER` (test stacks only), `LIGHTSTACK_KEYSTONE_RGW_COMPAT_TENANT_IDS`, and the `LIGHTSTACK_GLANCE_S3_*` family for Glance S3 storage.

Settings without an environment equivalent — such as the Keystone token TTL (`keystone.token_ttl`) and the service listen ports (`keystone.port`, `nova.port`, etc.) — are configured in `lightstack.yaml`.

### Port Mapping

Keep published API ports equal to the ports in discovery links and the service catalog:

```yaml
lightstack:
  ports:
    - "35357:35357"   # External:Internal
    - "8774:8774"
```

Lightstack replaces the request's port with each API's fixed advertised port. Publishing
Keystone as `35358:35357` still advertises `http://<host>:35357/v3` in discovery and
the catalog, so clients return to 35357. There is no advertised-port environment override.
Resolve conflicts by stopping the conflicting service or using a host where the standard
API ports are available. Changing only the Docker mapping is insufficient.

### Custom Configuration File

Mount your own `lightstack.yaml`:

```yaml
lightstack:
  volumes:
    - ./my-custom-config.yaml:/app/config/lightstack.yaml:ro
```

### PostgreSQL Configuration

```yaml
postgres:
  environment:
    POSTGRES_DB: lightstack
    POSTGRES_USER: lightstack
    POSTGRES_PASSWORD: secret  # CHANGE IN PRODUCTION!
    POSTGRES_INITDB_ARGS: "--encoding=UTF8 --locale=en_US.UTF-8"
  volumes:
    - postgres_data:/var/lib/postgresql
    # Optional: Custom init scripts
    - ./init-scripts:/docker-entrypoint-initdb.d:ro
```

---

## Management

### Start/Stop Services

```bash
# Start all services
docker compose -f deployments/docker-compose.yml up -d

# Stop all services (keeps data)
docker compose -f deployments/docker-compose.yml down

# Stop and remove volumes (DELETES ALL DATA!)
docker compose -f deployments/docker-compose.yml down -v

# Restart single service
docker compose -f deployments/docker-compose.yml restart lightstack
docker compose -f deployments/docker-compose.yml restart postgres
```

### View Logs

```bash
# All services
docker compose -f deployments/docker-compose.yml logs -f

# Specific service
docker compose -f deployments/docker-compose.yml logs -f lightstack
docker compose -f deployments/docker-compose.yml logs -f postgres

# Last N lines
docker compose -f deployments/docker-compose.yml logs lightstack --tail=50

# Since timestamp
docker compose -f deployments/docker-compose.yml logs --since="2026-03-07T20:00:00"
```

### Execute Commands in Containers

```bash
# lightstack container
docker exec -it lightstack /bin/sh

# PostgreSQL container
docker exec -it lightstack-postgres psql -U lightstack -d lightstack

# Run migrations manually (the image also runs this before every start; either backend)
docker exec lightstack /app/lightstack-migrate up

# Check migration status
docker exec lightstack /app/lightstack-migrate status
```

### Database Management

```bash
# Connect to database
docker exec -it lightstack-postgres psql -U lightstack -d lightstack

# List tables
docker exec lightstack-postgres psql -U lightstack -d lightstack -c "\dt"

# Query instances
docker exec lightstack-postgres psql -U lightstack -d lightstack \
  -c "SELECT id, name, status FROM instances;"

# Backup database
set -euo pipefail
umask 077
docker exec lightstack-postgres pg_dump -U lightstack lightstack > backup.sql.tmp
mv backup.sql.tmp backup.sql
```

For same-version recovery, stop all API writers and restore into an empty application-owned
database. Follow [OPERATIONS](OPERATIONS.md#database-restore), then run:

```bash
docker exec -i lightstack-postgres psql -v ON_ERROR_STOP=1 -U lightstack lightstack < backup.sql
```

### Running on SQLite (single node)

A single node can run without the PostgreSQL container: point the database at a file on a volume
of its own, so it outlives the container.

```yaml
services:
  lightstack:
    environment:
      LIGHTSTACK_DB_URL: "sqlite:///var/lib/lightstack/db/lightstack.db"
      LIGHTSTACK_NODE_NAME: "node-a"   # stable across container recreation
    volumes:
      - lightstack-db:/var/lib/lightstack/db
volumes:
  lightstack-db:
    name: lightstack-db   # un-prefixed, so the live backup below mounts this volume, not a project-prefixed one
```

Drop the `postgres` service and the `depends_on` entry that waits for it. `lightstack-migrate`
creates and migrates the file on the first start; the `database ready` log line names it.
`neutron.vxlan_enabled` must stay off. Back the database up with `lightstack-migrate backup`, never
by copying the files while Lightstack runs ([Backup and restore on SQLite](#backup-and-restore-on-sqlite)).

The KVM stack (`deployments/docker-compose-kvm.yml`) needs no edit: it mounts the whole state root
at the same path, so `LIGHTSTACK_DB_URL=sqlite:///var/lib/lightstack/db/lightstack.db` in the
environment of `docker compose` — or that URL as `database.url` in its config — selects SQLite.
It ships a stable `LIGHTSTACK_NODE_NAME` (overridable per host) so block-storage recovery survives a
container recreation: on Docker the container's hostname defaults to its container id and changes when
the container is recreated, which would otherwise hide a predecessor's unfinished creates from the
startup sweep ([README-KVM.md](../deployments/README-KVM.md)).

### Backup and restore on SQLite

These procedures are for the **real-mode** stack, `deployments/docker-compose-kvm.yml`, which mounts the
whole state root (`/var/lib/lightstack` by default) from the host at the same path. Backups go to
`<state_path>/backups`, so they land on the host. Stub-mode SQLite stacks such as
`docker-compose-sqlite.yml` keep only `db/` on a volume and are not backed up. On PostgreSQL use
`pg_dump` ([Database Management](#database-management)); `backup` and `check` refuse a PostgreSQL URL
and say so.

```bash
KVM="docker compose -f deployments/docker-compose-kvm.yml"
CFG=/opt/lightstack/config/lightstack.yaml       # the stack's config path; flags go before a file name
```

**Take a backup** while Lightstack runs. `lightstack-migrate backup` copies the database consistently
from inside it:

```bash
$KVM exec lightstack /app/lightstack-migrate backup -config $CFG
# ✅ Backup written to /var/lib/lightstack/backups/lightstack-20261028T143000Z.db
```

The backup is one file (no `-wal`/`-shm`), `0600` in a `0750` directory, named after its UTC time, and
an existing file is never overwritten — pass a name to choose one. It is on the host's disk: copy it
off the host. Nothing prunes old backups.

**Check integrity**, also while running. It exits non-zero and lists the problems on a damaged
database, and refuses one that holds no Lightstack schema (an empty file passes SQLite's own check),
one that lacks any table, index or column its schema version requires (it lists them), and one an
interrupted migration left marked dirty:

```bash
$KVM exec lightstack /app/lightstack-migrate check -config $CFG
```

**Restore.** Delete `lightstack.db-wal` and `lightstack.db-shm` before putting the backup in place:
left there, SQLite replays the old write-ahead log onto the restored file and brings back the data
written after the backup.

```bash
$KVM stop lightstack
$KVM run --rm --entrypoint sh lightstack
```

In that container (same mounts and environment as the service):

```sh
S=/var/lib/lightstack                            # state_path
rm -f $S/db/lightstack.db-wal $S/db/lightstack.db-shm
cp $S/backups/lightstack-20261028T143000Z.db $S/db/lightstack.db
chmod 600 $S/db/lightstack.db
/app/lightstack-migrate check -config /opt/lightstack/config/lightstack.yaml
exit
```

```bash
$KVM start lightstack
```

A backup from an older Lightstack is migrated forward on start; one from a **newer** Lightstack is
refused (`the database is at migration version N, but this Lightstack knows versions up to M`).

**Recovery.** Restore the latest backup that passes `check`; what was written after it is lost.
Without a usable backup, salvage with the `sqlite3` shell's `.recover`. The image ships no `sqlite3`,
and Debian's and Ubuntu's builds cannot run `.recover` (`no such table: sqlite_dbpage`), so stop
Lightstack, copy `lightstack.db` with its `-wal` and `-shm` (one database, three files) into one
directory, and use Alpine's:

```bash
docker run --rm -v "$PWD":/w docker.io/library/alpine:3.24 sh -c 'umask 077 && apk add -q sqlite && sqlite3 /w/lightstack.db ".recover" | sqlite3 /w/recovered.db && chown "$(stat -c %u:%g /w/lightstack.db)" /w/recovered.db'
```

The result is best effort: restore `recovered.db` with the steps above, whose `check` refuses a file
that holds no Lightstack schema, or only part of it, and lists what is missing.

### Update Lightstack

```bash
# Pull latest code
git pull

# Rebuild image
docker compose -f deployments/docker-compose.yml build lightstack

# Restart with new image
docker compose -f deployments/docker-compose.yml up -d
```

---

## Troubleshooting

### Service Won't Start

**Symptom:** Container exits immediately

**Debug:**
```bash
# Check exit reason
docker compose -f deployments/docker-compose.yml logs lightstack

# Common issues:
# - Database not ready: wait 10 seconds
# - Port conflict: change port in deployments/docker-compose.yml
# - Migration failure: check postgres logs
```

### Port Already in Use

**Symptom:** `Bind for 0.0.0.0:35357 failed: port is already allocated`

**Solution:**
```bash
# Find what's using the port
lsof -i:35357

# Option 1: Stop the conflicting process after identifying it
PID=REPLACE_WITH_IDENTIFIED_PID
kill "$PID"
```

For an API-port conflict, stop the conflicting service or move the stack to a host with
the standard API ports available. Preserve the published API ports as explained in
[Port Mapping](#port-mapping), so discovery and catalog URLs remain reachable.

### Database Connection Failed

**Symptom:** `failed to connect to postgres`

**Debug:**
```bash
# Check postgres is running
docker compose -f deployments/docker-compose.yml ps postgres

# Check postgres logs
docker compose -f deployments/docker-compose.yml logs postgres

# Test connection from lightstack container
docker exec lightstack nc -zv postgres 5432
```

**Solution:**
```bash
# Restart postgres
docker compose -f deployments/docker-compose.yml restart postgres

# Wait for healthy status
docker compose -f deployments/docker-compose.yml ps
```

### Health Check Failing

**Symptom:** `lightstack   Up 2 minutes (unhealthy)`

**Debug:**
```bash
# Check what health check expects
docker inspect lightstack | jq '.[0].Config.Healthcheck'

# Manually run health check
docker exec lightstack curl -f http://localhost:35357/v3
```

**Common fixes:**
```bash
# Wait longer (first start takes 30s for migrations)
docker compose -f deployments/docker-compose.yml ps

# Check lightstack is actually listening
docker exec lightstack netstat -tlnp

# Restart service
docker compose -f deployments/docker-compose.yml restart lightstack
```

### Migrations Failed

**Symptom:** `migration failed: relation "users" does not exist`

**Solution:**
```bash
# Check migration status
docker exec lightstack /app/lightstack-migrate status

# Reset and rerun (⚠️ DELETES ALL DATA)
docker exec lightstack /app/lightstack-migrate reset
docker exec lightstack /app/lightstack-migrate up

# Or: Fresh start
docker compose -f deployments/docker-compose.yml down -v
docker compose -f deployments/docker-compose.yml up -d
```

### Container Out of Memory

**Symptom:** Container killed by OOM killer

**Solution:**
```bash
# Increase Docker memory limit (Docker Desktop → Settings → Resources)

# Or limit container memory in docker-compose.yml:
lightstack:
  deploy:
    resources:
      limits:
        memory: 512M
      reservations:
        memory: 256M
```

---

## Advanced Topics

### Multi-Architecture Support

Lightstack Docker images support both ARM64 and AMD64 architectures.

**Build for current platform:**
```bash
docker compose -f deployments/docker-compose.yml build lightstack
```

**Build for specific platform:**
```bash
docker buildx build \
  --platform linux/amd64 \
  -t lightstack:amd64 \
  -f build/package/Dockerfile \
  .
```

**Build for both platforms:**
```bash
docker buildx build \
  --platform linux/amd64,linux/arm64 \
  -t lightstack:latest \
  -f build/package/Dockerfile \
  .
```

See [MULTIARCH.md](MULTIARCH.md) for detailed multi-architecture guide.

### Production Deployment

**Recommendations for production:**

1. **Change default credentials:**
   ```yaml
   postgres:
     environment:
       POSTGRES_PASSWORD: "<strong-random-password>"

   lightstack:
     environment:
       LIGHTSTACK_JWT_SECRET: "<strong-random-secret>"
   ```

2. **Use secrets management:**
   ```yaml
   services:
     postgres:
       environment:
         POSTGRES_PASSWORD_FILE: /run/secrets/db_password
       secrets:
         - db_password

   secrets:
     db_password:
       file: ./secrets/db_password.txt
   ```

3. **Enable TLS:**
   - Terminate TLS at a reverse proxy (nginx, traefik) — the binary has no TLS listener
   - Set `LIGHTSTACK_ENDPOINT_SCHEME=https` so advertised URLs and the catalog use https

4. **Resource limits:**
   ```yaml
   lightstack:
     deploy:
       resources:
         limits:
           cpus: '2.0'
           memory: 2G
         reservations:
           cpus: '0.5'
           memory: 512M
   ```

5. **Logging:**
   ```yaml
   lightstack:
     logging:
       driver: "json-file"
       options:
         max-size: "10m"
         max-file: "3"
   ```

6. **Backups:**
   ```bash
   # Install the checked backup script from OPERATIONS.md first.
   0 2 * * * /usr/local/bin/lightstack-backup.sh
   ```

### Monitoring

**Health check endpoint:**
```bash
curl http://localhost:35357/v3
```

**Prometheus metrics** — planned, not yet implemented (no `/metrics` endpoint or
9090 listener exists as of v0.6.x; see [OPERATIONS.md](OPERATIONS.md#monitoring)
for what the health endpoints provide today):
```bash
# curl http://localhost:9090/metrics   # (the endpoint above, once implemented)
```

**Container stats:**
```bash
docker stats lightstack lightstack-postgres
```

### Custom Dockerfile

Create your own Dockerfile based on ours:

```dockerfile
FROM lightstack:latest

# Add custom CA certificates
COPY custom-ca.crt /usr/local/share/ca-certificates/
RUN update-ca-certificates

# Add custom scripts
COPY my-init.sh /app/init.sh
RUN chmod +x /app/init.sh

CMD ["/app/init.sh"]
```

---

## Performance Tuning

### PostgreSQL Tuning

```yaml
postgres:
  command:
    - "postgres"
    - "-c"
    - "shared_buffers=256MB"
    - "-c"
    - "effective_cache_size=1GB"
    - "-c"
    - "max_connections=100"
```

### Lightstack Connection Pool

Connection pool settings are configured in `lightstack.yaml` (not via environment variables):

```yaml
database:
  max_connections: 50
  min_connections: 2
  max_conn_lifetime: 1h
  max_conn_idle_time: 10m
  health_check_period: 30s
```

Mount the adjusted file as shown in [Custom Configuration File](#custom-configuration-file).

---

## Summary

**Docker Compose deployment provides:**
- ✅ One-command deployment (`docker compose -f deployments/docker-compose.yml up -d`)
- ✅ Automatic health checks
- ✅ Data persistence
- ✅ Easy updates (`docker compose -f deployments/docker-compose.yml build && docker compose -f deployments/docker-compose.yml up -d`)
- ✅ Multi-architecture support (ARM64 + AMD64)
- ✅ Evaluation configuration; replace the development credentials before exposing services

**Next steps:**
- [QUICKSTART.md](QUICKSTART.md) - Create your first VM
- [CONFIGURATION.md](CONFIGURATION.md) - Advanced configuration
- [OPERATIONS.md](OPERATIONS.md) - Production deployment
- [MULTIARCH.md](MULTIARCH.md) - Multi-architecture builds

# Operations Guide

**📚 Complete Documentation**: See **[INDEX.md](INDEX.md)** for full documentation index with learning paths.


Day-to-day operations, monitoring, and maintenance for Lightstack deployments.

---

## Table of Contents

- [Overview](#overview)
- [Daily Operations](#daily-operations)
- [Monitoring](#monitoring)
- [Backup and Recovery](#backup-and-recovery)
- [Maintenance](#maintenance)
- [Troubleshooting](#troubleshooting)
- [Security](#security)
- [Performance](#performance)
- [High Availability](#high-availability)

---

## Overview

This guide covers operational tasks for running Lightstack in production environments.

**Target audience:** System administrators, DevOps engineers, SREs

---

## Daily Operations

### Check System Status

```bash
# Docker deployment
docker compose -f deployments/docker-compose.yml ps

# Expected output:
# NAME           STATUS
# lightstack            Up (healthy)
# lightstack-postgres   Up (healthy)

# Systemd deployment
sudo systemctl status lightstack
sudo systemctl status postgresql
```

### View Logs

```bash
# Docker
docker compose -f deployments/docker-compose.yml logs lightstack --tail=100 --follow

# Systemd
sudo journalctl -u lightstack -f

# Check for errors
docker compose -f deployments/docker-compose.yml logs lightstack | grep -i error
```

### Resource Usage

```bash
# Docker container stats
docker stats lightstack lightstack-postgres

# System resources
top
htop
vmstat 1
```

### Check API Health

```bash
# Keystone
curl http://localhost:35357/v3
# Should return: {"version": {...}}

# Nova
curl http://localhost:8774/v2.1
# Should return: {"versions": [...]}

# Neutron
curl http://localhost:9696/v2.0
# Should return: {"versions": [...]}

# JSON version discovery on every API except metadata, whose GET / is plain text.
# Placement :8778 is a stub whose version discovery answers too, if you run it reachable.
for port in 35357 8774 9696 8776 9292 8778; do
  echo "Port $port: $(curl -s http://localhost:$port | jq -r '.version.status // .versions[0].status // "ERROR"')"
done
# Metadata: a plain-text answer, so just check the status code.
curl -sf http://localhost:8775/ >/dev/null && echo "Port 8775: ok" || echo "Port 8775: ERROR"
```

### Database Health

```bash
# Docker
docker exec lightstack-postgres psql -U lightstack -d lightstack -c "SELECT version();"

# Check database size
docker exec lightstack-postgres psql -U lightstack -d lightstack -c "
  SELECT pg_size_pretty(pg_database_size('lightstack')) AS size;
"

# Check table sizes
docker exec lightstack-postgres psql -U lightstack -d lightstack -c "
  SELECT schemaname, tablename, pg_size_pretty(pg_total_relation_size(schemaname||'.'||tablename)) AS size
  FROM pg_tables
  WHERE schemaname = 'public'
  ORDER BY pg_total_relation_size(schemaname||'.'||tablename) DESC
  LIMIT 10;
"
```

### Active Resources

```bash
# Using OpenStack CLI
source ~/.lightstack-env

# Count active resources
openstack server list --all-projects | wc -l
openstack network list --all-projects | wc -l
openstack volume list --all-projects | wc -l

# Resource usage by project
openstack server list --all-projects -f json | jq 'group_by(.Project) | map({project: .[0].Project, count: length})'
```

---

## Monitoring

### Metrics to Monitor

**Service Health:**
- API response times (target: <50ms p95)
- API error rates (target: <1%)
- Service uptime (target: 99.9%)

**Resource Usage:**
- CPU usage (target: <80%)
- Memory usage (target: <85%)
- Disk usage (target: <80%)
- Database connections (target: <80% of max)

**Business Metrics:**
- Total VMs
- Total networks
- Total volumes
- Quota utilization per project

### Health Check Endpoints

```bash
# Keystone health
curl http://localhost:35357/v3

# Nova health
curl http://localhost:8774/v2.1

# Database connectivity (via API)
openstack token issue
```

### Log Monitoring

**Important log patterns to watch:**

```bash
# Errors
docker compose -f deployments/docker-compose.yml logs lightstack | grep -i "ERROR"

# Authentication failures
docker compose -f deployments/docker-compose.yml logs lightstack | grep "authentication failed"

# Database issues
docker compose -f deployments/docker-compose.yml logs lightstack | grep "database"

# Slow queries (if debug logging enabled)
docker compose -f deployments/docker-compose.yml logs lightstack | grep "slow query"
```

### Alerting Rules

**Critical alerts:**
- Service down (any API unreachable for >1 minute)
- Database connection failure
- Disk usage >90%
- Memory usage >95%

**Warning alerts:**
- API response time >100ms (p95)
- Error rate >5%
- Disk usage >80%
- High database connection usage (>80%)

### Prometheus Metrics (Future)

Lightstack exposes **no `/metrics` endpoint and no Prometheus listener as of
v0.6.x** — the monitoring surface today is the per-service health endpoints
(`lightstack healthcheck`, `/livez` and `/readyz`) and
the structured JSON logs. A Prometheus exporter is planned; when it ships, the
expected shape is:

```bash
# Endpoint (once implemented)
curl http://localhost:9090/metrics
```

**Planned metric names** (illustrative — none exist yet):
- `lightstack_api_requests_total{service="nova",method="POST",status="200"}`
- `lightstack_api_request_duration_seconds{service="nova"}`
- `lightstack_database_connections{state="active"}`
- `lightstack_instances_total{state="active"}`

---

## Backup and Recovery

### Database Backup

**Automated daily backup:**

```bash
#!/bin/bash
# /usr/local/bin/lightstack-backup.sh

set -euo pipefail
umask 077
BACKUP_DIR="${LIGHTSTACK_BACKUP_DIR:-/backups/lightstack}"
DATE=$(date +%Y%m%d-%H%M%S)
BACKUP_FILE="$BACKUP_DIR/lightstack-$DATE.sql.gz"

mkdir -p "$BACKUP_DIR"
TEMP_BACKUP=$(mktemp "$BACKUP_DIR/.lightstack-backup.XXXXXX")
trap 'rm -f "$TEMP_BACKUP"' EXIT

# Publish only a successful, readable dump. pipefail preserves pg_dump failures.
docker exec lightstack-postgres pg_dump -U lightstack lightstack | gzip > "$TEMP_BACKUP"
gzip -t "$TEMP_BACKUP"
mv "$TEMP_BACKUP" "$BACKUP_FILE"

# Prune only after publishing a valid backup.
find "$BACKUP_DIR" -name "lightstack-*.sql.gz" -mtime +7 -delete

echo "Backup completed: $BACKUP_FILE"
```

**Crontab entry:**
```bash
# Daily backup at 2 AM
0 2 * * * /usr/local/bin/lightstack-backup.sh
```

**Manual backup:**
```bash
# Backup
set -euo pipefail
umask 077
docker exec lightstack-postgres pg_dump -U lightstack lightstack > lightstack-backup.sql.tmp
mv lightstack-backup.sql.tmp lightstack-backup.sql

# Compressed backup
docker exec lightstack-postgres pg_dump -U lightstack lightstack | gzip > lightstack-backup.sql.gz.tmp
gzip -t lightstack-backup.sql.gz.tmp
mv lightstack-backup.sql.gz.tmp lightstack-backup.sql.gz
```

### Database Restore

Restore into an empty database owned by the application role, using the database version
and Lightstack build matching the backup. Stop every API writer first. Choose one input
format below; do not overlay a dump onto an already populated database. `ON_ERROR_STOP`
makes an SQL error fail the command, and `pipefail` also detects decompression failures.

```bash
# Stop lightstack (prevent writes during restore)
set -euo pipefail
docker compose -f deployments/docker-compose.yml stop lightstack

# Restore from backup
docker exec -i lightstack-postgres psql -v ON_ERROR_STOP=1 -U lightstack lightstack < lightstack-backup.sql
```

For a compressed dump instead, run:

```bash
set -euo pipefail
gunzip -c lightstack-backup.sql.gz | docker exec -i lightstack-postgres psql -v ON_ERROR_STOP=1 -U lightstack lightstack
```

After the selected restore succeeds:

```bash
# Start lightstack
docker compose -f deployments/docker-compose.yml start lightstack
```

### Configuration Backup

**Backing storage also needs a backup.** A database dump does not include VM disks or
image/volume bytes. Back up local `state_path` data consistently with the database,
stopping guests or using a consistent storage snapshot. For RBD/S3, use the backend's
backup procedures. Restore backing data before starting real-mode guests; database
records alone cannot recover their disks. SQLite databases require their own consistent
backup through `lightstack-migrate backup`.

```bash
# Backup configuration
cp deployments/docker-compose.yml deployments/docker-compose.yml.backup-$(date +%Y%m%d)
cp config/lightstack.yaml config/lightstack.yaml.backup-$(date +%Y%m%d)

# Or tar everything:
tar -czf lightstack-config-$(date +%Y%m%d).tar.gz deployments/ config/
```

### Disaster Recovery Plan

**Recovery Time Objective (RTO):** <1 hour
**Recovery Point Objective (RPO):** <24 hours (daily backups)

**Recovery steps:**
1. Install Lightstack on new system
2. Restore configuration files
3. Restore database from backup
4. Restore matching backing storage, then start services
5. Verify all APIs respond
6. Check resource counts

```bash
# Recovery script
#!/bin/bash
set -euo pipefail

# Use a fresh recovery host/database and the Lightstack build matching the dump.
# Verify the archive first; restore backing storage separately.
BACKUP_ARCHIVE=/backups/lightstack/latest.sql.gz
test -r "$BACKUP_ARCHIVE"
gzip -t "$BACKUP_ARCHIVE"

# 1. Setup
cd /opt/lightstack

# 2. Restore config (from backup location)
cp /backups/config/docker-compose.yml deployments/
cp /backups/config/lightstack.yaml config/

# 3. Start database only
docker compose -f deployments/docker-compose.yml up -d postgres
for attempt in {1..30}; do
  if docker exec lightstack-postgres pg_isready -U lightstack >/dev/null; then break; fi
  sleep 2
done
docker exec lightstack-postgres pg_isready -U lightstack >/dev/null

# 4. Restore database
gunzip -c "$BACKUP_ARCHIVE" | docker exec -i lightstack-postgres psql -v ON_ERROR_STOP=1 -U lightstack lightstack

# 5. Start lightstack
docker compose -f deployments/docker-compose.yml up -d lightstack

# 6. Verify
curl --fail --retry 30 --retry-connrefused --retry-delay 1 --max-time 5 http://localhost:35357/readyz
source ~/.lightstack-env
openstack token issue

echo "Recovery complete!"
```

---

## Maintenance

### Update Lightstack

```bash
# Backup first!
./lightstack-backup.sh

# Pull latest code
cd /opt/lightstack
git pull

# Rebuild image
docker compose -f deployments/docker-compose.yml build lightstack

# Stop and start (runs migrations automatically)
docker compose -f deployments/docker-compose.yml down
docker compose -f deployments/docker-compose.yml up -d

# Verify
docker compose -f deployments/docker-compose.yml ps
docker compose -f deployments/docker-compose.yml logs lightstack --tail=50
```

### Database Migrations

```bash
# Check current migration version
docker exec lightstack /app/lightstack-migrate status

# Run pending migrations
docker exec lightstack /app/lightstack-migrate up
```

Migrations start at the backend-specific `001` baseline. Pending schema changes are
timestamped fragments under `migrations/next/`, assembled into one migration per release;
numbered migrations on main are immutable. See [the migration rules](../migrations/README.md).

**A down migration can delete data.** At version `001`, `down` drops the entire
application schema. For an applied release migration (`002` or later), first inspect its
down SQL, back up the database, and stop every server using it. Use the migration tool
and configuration matching that database. For the single-node Compose stack:

```bash
# Only after checking the version, reviewing the down SQL, and backing up:
docker compose -f deployments/docker-compose.yml stop lightstack
docker compose -f deployments/docker-compose.yml run --rm --no-deps lightstack \
  /app/lightstack-migrate down
```

`down` asks for `yes` interactively; `reset` asks for `RESET`, and `goto`/`force` also
prompt. Do not automatically confirm an operation before checking what it will remove.
Restart only a build compatible with the resulting schema.

**Returning to a pre-squash release requires a recreated database or a backup taken before
the upgrade.** A down migration cannot restore the old migration history. Never run an
earlier binary on a squashed database; see [UPGRADING.md](UPGRADING.md#the-migration-squash).

### Database Maintenance

```bash
# Vacuum database (reclaim space)
docker exec lightstack-postgres psql -U lightstack -d lightstack -c "VACUUM ANALYZE;"

# Reindex (improve query performance)
docker exec lightstack-postgres psql -U lightstack -d lightstack -c "REINDEX DATABASE lightstack;"

# Check for table bloat
docker exec lightstack-postgres psql -U lightstack -d lightstack -c "
  SELECT schemaname, tablename,
         pg_size_pretty(pg_total_relation_size(schemaname||'.'||tablename)) AS size
  FROM pg_tables
  WHERE schemaname = 'public'
  ORDER BY pg_total_relation_size(schemaname||'.'||tablename) DESC;
"
```

### Log Rotation

**Docker logs:**
```yaml
# docker-compose.yml
services:
  lightstack:
    logging:
      driver: "json-file"
      options:
        max-size: "10m"
        max-file: "3"
```

**Systemd logs:**
```bash
# /etc/systemd/journald.conf
SystemMaxUse=1G
SystemKeepFree=2G
```

### Cleanup Old Data

```bash
# Deleted VMs: live instance rows are removed, while deleted_instances
# preserves usage history. Keep those records according to your accounting
# policy; Nova prunes them after nova.instance_action_retention. To reclaim space
# left by dead rows in tables and indexes:
docker exec lightstack-postgres psql -U lightstack -d lightstack -c "VACUUM ANALYZE;"

# Identity tokens are JWTs, but revocation is recorded in token_revocation_events.
# Expired revocation events are pruned when new revocations are written;
# do not delete live events, which would make revoked tokens usable again.
# noVNC console tokens can be inspected and revoked with:
#   lightstack console-tokens list
#   lightstack console-tokens purge
```

---

## Troubleshooting

### Service Won't Start

**Check logs:**
```bash
docker compose -f deployments/docker-compose.yml logs lightstack
docker compose -f deployments/docker-compose.yml logs postgres
```

**Common issues:**
- Database not ready → Wait and retry
- Port conflict → Check `lsof -i:35357`
- Migration failure → Check database state
- Config error → Validate YAML syntax

### High CPU Usage

```bash
# Check container stats
docker stats lightstack

# Check processes inside container
docker exec lightstack top

# Check for slow queries (enable query logging)
docker exec lightstack-postgres psql -U lightstack -d lightstack -c "
  ALTER DATABASE lightstack SET log_min_duration_statement = 1000;
"
```

### High Memory Usage

```bash
# Check memory usage
docker stats lightstack

# Restart if memory leak suspected
docker compose -f deployments/docker-compose.yml restart lightstack
```

### Database Connection Exhaustion

```bash
# Check active connections
docker exec lightstack-postgres psql -U lightstack -d lightstack -c "
  SELECT count(*) FROM pg_stat_activity WHERE datname = 'lightstack';
"

# Kill idle connections
docker exec lightstack-postgres psql -U lightstack -d lightstack -c "
  SELECT pg_terminate_backend(pid)
  FROM pg_stat_activity
  WHERE datname = 'lightstack'
    AND state = 'idle'
    AND state_change < NOW() - INTERVAL '10 minutes';
"

# Increase max_connections in config
# config/lightstack.yaml:
# database:
#   max_connections: 50
```

### Disk Space Issues

```bash
# Check disk usage
df -h

# Check Docker volumes
docker system df

# Clean up old images/containers
docker system prune -a

# Check database size
docker exec lightstack-postgres psql -U lightstack -d lightstack -c "
  SELECT pg_size_pretty(pg_database_size('lightstack'));
"
```

---

## Security

### Security Checklist

**Configuration:**
- ✅ Changed default admin password
- ✅ Changed JWT secret
- ✅ Using SSL for database connection
- ✅ Firewall configured (only necessary ports open)
- ✅ Strong passwords for all accounts

**Network:**
- ✅ API behind reverse proxy (nginx, traefik)
- ✅ TLS/SSL enabled for all external access
- ✅ Internal services not exposed to internet

**Database:**
- ✅ Database password changed from default
- ✅ Database access restricted by IP
- ✅ Regular backups enabled
- ✅ Backup encryption enabled

### Rotate JWT Secret

```bash
# Generate once, persist securely for later recreations, and pass to the stack.
export LIGHTSTACK_JWT_SECRET="$(openssl rand -hex 32)"
docker compose -f deployments/docker-compose.yml up -d --no-deps --force-recreate lightstack

# Existing tokens must now be refused; users re-authenticate.
openstack token issue
```

Use the same secret on every node and recreate every affected container. Compose
`restart` keeps the old container environment, so it cannot apply an environment-based
rotation. For a mounted config file or a binary deployment, update that file and restart
the process. Verify that an old token is rejected and a newly issued token works.

### Change Admin Password

```bash
# Via OpenStack CLI (recommended)
openstack user set --password <new-secure-password> admin
# or, to change the credentials you authenticate with:
openstack user password set
```

> Rotate passwords through the Identity API so authorization, request validation and hashing
> run with the update. Direct SQL bypasses those behaviors even when it writes a valid bcrypt
> hash. Password updates do not revoke existing tokens; revoke them separately when required
> (see [token revocation](KEYSTONE_AUTH_FLOW.md#token-revocation)).

### Audit Logs

```bash
# Review recent authentication attempts
docker compose -f deployments/docker-compose.yml logs lightstack | grep "authentication"

# Review API access
docker compose -f deployments/docker-compose.yml logs lightstack | grep "POST\|DELETE"

# Failed login attempts
docker compose -f deployments/docker-compose.yml logs lightstack | grep "authentication failed"
```

### Firewall Configuration

```bash
# Allow only necessary ports
ufw allow 35357/tcp  # Keystone (if external)
ufw allow 8774/tcp   # Nova (if external)
ufw allow 9696/tcp   # Neutron (if external)

# Or allow only from specific IPs
ufw allow from 192.168.1.0/24 to any port 35357
```

---

## Performance

### Optimization Tips

**Database:**
```yaml
database:
  max_connections: 50          # Increase for high concurrency
  min_connections: 2
  max_conn_lifetime: 30m
  max_conn_idle_time: 10m
```

**PostgreSQL tuning:**
```sql
-- /var/lib/postgresql/19/docker/postgresql.conf
shared_buffers = 256MB         # 25% of RAM
effective_cache_size = 1GB     # 50-75% of RAM
work_mem = 16MB
maintenance_work_mem = 128MB
```

**Indexes:**
```sql
-- Ensure key indexes exist
CREATE INDEX IF NOT EXISTS idx_instances_project ON instances(project_id);
CREATE INDEX IF NOT EXISTS idx_instances_status ON instances(status);
CREATE INDEX IF NOT EXISTS idx_networks_project ON networks(project_id);
```

### Performance Monitoring

```bash
# API latency
time openstack server list

# Database query time
docker exec lightstack-postgres psql -U lightstack -d lightstack -c "
  SELECT query, mean_exec_time, calls
  FROM pg_stat_statements
  ORDER BY mean_exec_time DESC
  LIMIT 10;
"
```

### Scaling Guidelines

**Single-node limits:**
- ~100-200 concurrent VMs
- ~50-100 concurrent API requests
- ~1000 total VMs (database limited)

**When to scale:**
- CPU usage consistently >80%
- Memory usage >85%
- API response time >100ms (p95)
- Database connections >80% of max

**Scaling options:**
1. Vertical: Increase CPU/RAM
2. Horizontal: Add compute nodes (multi-node setup)
3. Database: Use managed PostgreSQL (RDS, Cloud SQL)

---

## High Availability

### Database HA

**Option 1: PostgreSQL Replication**
```yaml
# Primary-Replica setup
services:
  postgres-primary:
    image: postgres:19.0-alpine

  postgres-replica:
    image: postgres:19.0-alpine
```

> The `POSTGRES_REPLICATION_MODE` / `POSTGRES_MASTER_HOST` variables shown in earlier
> versions of this guide are not features of the stock `postgres` image — replication
> must be configured manually (or via Patroni; see [SCALING.md](SCALING.md)).

**Option 2: Managed Database**
- AWS RDS PostgreSQL
- Google Cloud SQL
- Azure Database for PostgreSQL

### Lightstack HA

**Load Balancer:**
```
           ┌─────────────┐
           │   HAProxy   │
           │  (VIP: IP)  │
           └──────┬──────┘
                  │
      ┌───────────┼───────────┐
      │           │           │
   ┌──▼──┐     ┌──▼──┐     ┌──▼──┐
   │ lightstack1│     │ lightstack2│     │ lightstack3│
   └─────┘     └─────┘     └─────┘
      │           │           │
      └───────────┼───────────┘
                  │
           ┌──────▼──────┐
           │  PostgreSQL │
           │  (Primary)  │
           └─────────────┘
```

**HAProxy config:**
```
frontend lightstack_keystone
    bind *:35357
    default_backend lightstack_keystone_backend

backend lightstack_keystone_backend
    balance roundrobin
    option httpchk GET /v3
    server lightstack1 10.0.0.1:35357 check
    server lightstack2 10.0.0.2:35357 check
    server lightstack3 10.0.0.3:35357 check
```

### CLI Subcommands

The `lightstack` binary ships operational subcommands. The server itself takes only
`--config` and `--migrations`; the subcommands add their own flags as shown:

```bash
# Inspect the release teardown without deleting anything
lightstack cleanup --dry-run

# Liveness/readiness probe for wrappers, orchestrators and health scripts
lightstack healthcheck [--ready|--live]

# Inspect or revoke noVNC console tokens
lightstack console-tokens list
lightstack console-tokens purge
```

**`lightstack cleanup` without `--dry-run` is destructive release teardown.** It destroys
and undefines all recorded libvirt domains, including running VMs; purges host networking;
removes local VM disks, images, volumes and console state; and removes the local SQLite
database after successful teardown. RBD and S3 data remain operator-owned. Use it when
uninstalling a release, with its matching configuration and database available for inventory,
as described in [UPGRADING.md](UPGRADING.md). It is not routine cleanup of deleted instances.

For the health script, prefer the built-in probe over a hand-rolled curl:

```bash
# Script: /usr/local/bin/lightstack-healthcheck.sh
#!/bin/bash
lightstack healthcheck --ready && exit 0 || exit 1
```

---

## Summary

**Key operations:**
- ✅ Daily health checks
- ✅ Log monitoring
- ✅ Regular backups
- ✅ Security audits
- ✅ Performance monitoring
- ✅ Database maintenance

**Automation opportunities:**
- Automated backups (cron)
- Log rotation (systemd/Docker)
- Health monitoring (Prometheus)
- Alert notifications (PagerDuty, Slack)

**Next steps:**
- [CONFIGURATION.md](CONFIGURATION.md) - Detailed configuration
- [DOCKER_DEPLOYMENT.md](DOCKER_DEPLOYMENT.md) - Docker-specific operations
- [TROUBLESHOOTING.md](TROUBLESHOOTING.md) - Detailed troubleshooting

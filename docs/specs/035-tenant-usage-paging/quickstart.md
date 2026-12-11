# Quickstart: Usage Reports — Paging and Upstream Parity

**Feature**: [spec.md](spec.md) | **Date**: 2026-12-08 (revised)

## 1. Database tests, both backends

```bash
make db-up
LIGHTSTACK_TEST_DB_URL='postgres://lightstack:secret@localhost:5432/lightstack?sslmode=disable' \
  go test ./internal/nova/ ./internal/database/ -run 'TenantUsage|DeletedInstance|SchemaParity|Fragment' -count=1
mkdir -p /tmp/ls-test
LIGHTSTACK_TEST_DB_URL='sqlite:///tmp/ls-test/t.db' \
  go test ./internal/nova/ ./internal/database/ -run 'TenantUsage|DeletedInstance|SchemaParity|Fragment' -count=1
```

RED before the change: paging, links, window, figures, state, `{}`, `detailed`, strict-query, the
deleted-instance record and its sweep all fail; authorization tests pass. GREEN after.

## 2. Gates

```bash
go vet ./...
make lint
make test        # once per backend, LIGHTSTACK_TEST_DB_URL set
```

`TestSQLConstructs` covers the new SQL on SQLite; `TestSchemaParity` the new table;
`TestFragmentsApplyInOrder` the fragment pair.

## 3. By hand against a running stack

```bash
docker compose -f deployments/docker-compose-horizon.yml up -d --build
source ~/.lightstack-env
openstack image create --disk-format qcow2 --container-format bare --file /etc/hostname usage-img
openstack server create --flavor m1.tiny --image usage-img u1
openstack server create --flavor m1.tiny --image usage-img u2
openstack server create --flavor m1.tiny --image usage-img u3
openstack server delete u3
T=$(openstack token issue -f value -c id)
P=$(openstack token issue -f value -c project_id)
S=$(date -u -d '-1 hour' +%Y-%m-%dT%H:%M:%S)
E=$(date -u -d '+1 hour' +%Y-%m-%dT%H:%M:%S)
U="http://localhost:8774/v2.1/os-simple-tenant-usage"
H='OpenStack-API-Version: compute 2.40'
curl -s -H "X-Auth-Token: $T" -H "$H" "$U/$P?start=$S&end=$E" | jq '.tenant_usage | {total_hours, total_vcpus_usage, n: (.server_usages|length), states: [.server_usages[].state], flavors: [.server_usages[].flavor]}'
```

Expected: three instances (u3 `terminated`), states `active`, flavors `"m1.tiny"`, and
`total_vcpus_usage` ≈ `total_hours` (m1.tiny has 1 vCPU).

```bash
curl -s -H "X-Auth-Token: $T" -H "$H" "$U/$P?start=$S&end=$E&limit=1" | jq '.tenant_usage.server_usages|length, .tenant_usage_links'
```

Expected: `1` and one `next` link; following the links takes 4 requests for 3 instances. Then:

```bash
curl -s -o /dev/null -w '%{http_code}\n' -H "X-Auth-Token: $T" -H "$H" "$U/$P?marker=$(uuidgen)"                      # 400
curl -s -o /dev/null -w '%{http_code}\n' -H "X-Auth-Token: $T" -H "$H" "$U/$P?limit=-1"                               # 400
curl -s -o /dev/null -w '%{http_code}\n' -H "X-Auth-Token: $T" -H "$H" "$U/$P?start=2026-12-01T00:00:00Z"             # 400
curl -s -o /dev/null -w '%{http_code}\n' -H "X-Auth-Token: $T" -H 'OpenStack-API-Version: compute 2.75' "$U/$P?foo=1" # 400
curl -s -o /dev/null -w '%{http_code}\n' -H "X-Auth-Token: $T" -H 'OpenStack-API-Version: compute 2.74' "$U/$P?foo=1" # 200
curl -s -H "X-Auth-Token: $T" -H "$H" "$U/$P?start=2020-01-01T00:00:00&end=2020-01-02T00:00:00"                        # {"tenant_usage":{}}
curl -s -H "X-Auth-Token: $T" -H "$H" "$U?start=$S&end=$E" | jq '[.tenant_usages[] | has("server_usages")] | unique'  # [false]
curl -s -H "X-Auth-Token: $T" -H "$H" "$U?start=$S&end=$E&detailed=1" | jq '[.tenant_usages[] | has("server_usages")] | unique' # [true]
```

## 4. Horizon pass (FR-024, SC-001, SC-002)

With the stack from §3, sign in at `http://localhost:${HORIZON_HTTP_PORT:-80}` as `admin`, open
Project → Overview, then Admin → Overview. Both render; the Usage Summary's "VCPU Hours" equals the
report's `total_vcpus_usage` for the same window. Count the usage requests of one view:

```bash
docker logs lightstack 2>&1 | grep -c '"path":"/v2.1/os-simple-tenant-usage'
```

Before and after one Overview view: the difference is 2 per report (page + empty page), and it stays
there.

## 5. Contract suite

```bash
go test ./test/contract/nova/ -run TenantUsage -count=1
```

gophercloud's pager at `Limit: 1` ends after N+1 requests with each instance once; windows are sent
in upstream's format.

## 6. Retention

With `nova.instance_action_retention: 1m` and `nova.state_reconcile_interval: 30s`, delete a server,
wait two minutes, and request a window covering its run: it is gone from the report, and its id is an
unknown marker.

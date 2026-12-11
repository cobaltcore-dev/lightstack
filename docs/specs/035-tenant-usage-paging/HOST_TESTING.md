# Host testing guide — SPEC-035 usage reports: paging and upstream parity (stub mode, one host)

Validates cloud-storage#667 on one host. Horizon's Project and Admin Overview must load once a project has
instances, with a fixed number of usage requests (SC-001, SC-002). `os-simple-tenant-usage` must page,
window, count and refuse as Nova does (FR-001–FR-021). Deleting a project must leave its resources, as
upstream, and rolling the release back must be refused while such resources exist (FR-025–FR-029).

Run all commands from the repo root, top to bottom: §0, §1, §2, §3. Shell **T1** runs everything.

The run builds the branch into an image and starts it in an isolated Compose stack:
- **Stack:** PostgreSQL, memcached, Lightstack and the kolla Horizon 2025.2 image, all in containers named
  `ls667-*` on a network of their own.
- **Published ports:** five, none of Lightstack's own, so a Lightstack already running on the host is
  never touched:
  - Keystone on `127.0.0.1:45357`;
  - Nova on `127.0.0.1:48774`;
  - Neutron on `127.0.0.1:49696` and Cinder on `127.0.0.1:48776`, which 2.10 deletes through;
  - Horizon on `:8080`.
- **Retention:** the stack's configuration shortens `nova.instance_action_retention` to 60 s, so 2.8 can
  watch the sweep.

To start over, run §3 first.

| Validates | Proved in |
|---|---|
| #667 AC 1, 2, 4, 5; FR-001–FR-007; SC-003, SC-004: paging, next link, last-instance marker, page totals | 2.1 |
| US3; FR-010–FR-016: the window, hours inside it, hour-weighted totals, flavor name, launch time, VM state | 2.2 |
| #667 AC 3; FR-003, FR-005, FR-010, FR-020, FR-021; SC-007: every refusal, the 2.74/2.75 boundary, and a member refused the every-project report | 2.3 |
| #667 AC 6; FR-009, FR-018; SC-008: below 2.40, and the empty report `{}` | 2.4 |
| FR-007, FR-019: the every-project report's `detailed` flag and its next link | 2.5 |
| #667 AC 8; SC-001, SC-002, US1: Horizon's Overviews with instances | 2.6 |
| FR-005, FR-017; SC-006: a deleted server's record, `terminated`, and its marker | 2.7 |
| FR-017, clarification Q5: the sweep removes the record after the retention | 2.8 |
| US7; FR-025–FR-028, FR-031: deleting a project removes its role assignment, credential and its token's validity, keeps its server, network and volume and another project's port, and its server is still reported and deletable | 2.9 |
| FR-027, FR-029: rolling the release back is refused while a deleted project's resources exist, and works once an administrator has deleted them through the APIs | 2.10 |

Not host-tested here, each covered by the unit tests named:
- **Both database backends.** The stack runs PostgreSQL; every unit test runs on both.
- **A marker from another project.** `TestTenantUsagePagingMarkers`.
- **One project split across pages of the every-project report (FR-008).** `TestTenantUsagePagingIndex`.
- **The 1000-instance cap below 2.40 (FR-009).** `TestTenantUsageBelow240`.
- **The other window formats and the default window (FR-010).** `TestTenantUsageRefusals`,
  `TestTenantUsageDefaultWindow`.
- **An instance without a flavor (FR-014), every state of the map (FR-016).** `TestTenantUsageFigures`,
  `TestTenantUsageStateMap`.
- **Every kind of resource a project's deletion keeps (FR-026, SC-009).** `TestDeleteProjectKeepsResources`;
  2.9 samples a server, a network, a port and a volume.
- **The rollback on SQLite, and a migration fragment with foreign keys off (FR-029, FR-030).**
  `TestFragmentForeignKeysOff`; 2.10 rolls back on PostgreSQL.
- **The `openstack` CLI.** The stack's catalog names container hosts, so the client cannot follow it from
  the host. `test/cli/bin/run.sh --suite compute` covers it.
- **Real mode.** That pass runs on the real-mode stack.

Every next link names port `8774`, the port the service listens on inside its container. The steps follow
a link's path and query on `127.0.0.1:48774`.

---

## 0. Prerequisites

One block; it needs no root. It needs:
- Docker or Podman, either, with `compose` (`docker compose`, or `podman compose` backed by
  podman-compose or docker-compose): builds the branch's image and runs the stack.
- `curl`, `jq`, `uuidgen`: the client side.
- `ss`, `date` (GNU, for `-d`), `sed`, `grep`, `awk`, `sort`: setup and checks.

```bash
missing=0
for t in curl jq uuidgen ss date sed grep awk sort; do command -v $t >/dev/null || { echo "MISSING: $t"; missing=1; }; done
command -v podman >/dev/null || command -v docker >/dev/null || { echo "MISSING: docker or podman"; missing=1; }
ENGINE=$(command -v podman || command -v docker)
[ -n "$ENGINE" ] && { $ENGINE compose version >/dev/null 2>&1 || { echo "MISSING: $ENGINE compose"; missing=1; }; }
date -u -d '3 days ago' +%F >/dev/null 2>&1 || { echo "MISSING: GNU date (date -d)"; missing=1; }
jq --version; curl --version | head -1; [ -n "$ENGINE" ] && $ENGINE --version
[ "$missing" = 0 ] && echo "PREREQS OK" || echo "PREREQS FAILED: install the missing tools above, then re-run"
```

**Pass =** `PREREQS OK`, no `MISSING:` line.

Install anything reported missing yourself before going on; this runbook installs nothing.

---

## 1. Setup steps

**Shell T1** — keep it for the whole run.

The block first refuses to run:
- outside the repo root;
- while port `45357`, `48774`, `48776`, `49696` or `8080` is taken;
- while a container named `ls667-*` exists.

It records the engine's image IDs, so §3 can remove exactly the images the run adds. Then:
- **Image and configuration:** it builds the branch into `localhost/lightstack:ls667` (a few minutes) and
  copies `deployments/horizon-config` to `/tmp/ls667`. It writes `/tmp/ls667/lightstack.yaml`, the
  branch's `config/lightstack.yaml` with `state_reconcile_interval: 5s` and
  `instance_action_retention: 60s` added under `nova:`.
- **Stack:** it writes `/tmp/ls667/compose.yml` and starts the stack.
- **Env file:** it writes `/tmp/ls667.env`, which every later block sources. It holds the endpoints, an admin
  token, the fixture ids and the window, plus helpers:
  - `usage <version> <path>`: one usage request;
  - `answer`: the status and, for a refusal, its message;
  - `sql`: `psql` in the stack's database;
  - `hview`: one Horizon page.

Last, it seeds five instances of `m1.tiny` (1 vCPU, 512 MB, 1 GB) in the `default` project, around a window
three days back, `WS`..`WE`, ten hours long:

| Var | Launched | Status | In the window |
|---|---|---|---|
| `A` | `WS` − 2 h | `ACTIVE` | yes, 10 h |
| `BV` | `WS` + 4 h | `ACTIVE` | yes, 6 h; deleted in 2.7 |
| `C` | `WS` + 8 h | `SHUTOFF` | yes, 2 h |
| `D` | never | `ERROR` | no |
| `E` | `WS` + 11 h | `ACTIVE` | no |

```bash
ENGINE=$(command -v podman || command -v docker)
if [ ! -f build/package/Dockerfile ] || [ ! -d deployments/horizon-config ]; then
  echo "STOP: run this from the repo root"
elif ss -lnt | grep -qE ':(45357|48774|48776|49696|8080) '; then
  echo "STOP: port 45357, 48774, 48776, 49696 or 8080 is taken (ss -lnt shows which); free it, then re-run this block"
elif $ENGINE ps -a --format '{{.Names}}' | grep -q '^ls667-'; then
  echo "STOP: a container named ls667-* exists; run §3, then re-run this block"
else
  rm -rf /tmp/ls667; mkdir -p /tmp/ls667
  $ENGINE images -q --no-trunc | sort -u > /tmp/ls667-images-before
  $ENGINE build -q -t localhost/lightstack:ls667 -f build/package/Dockerfile . | tail -1
  cp -r deployments/horizon-config /tmp/ls667/horizon-config
  awk '{print} /^nova:/{print "  state_reconcile_interval: 5s"; print "  instance_action_retention: 60s"}' config/lightstack.yaml > /tmp/ls667/lightstack.yaml
  cat > /tmp/ls667/compose.yml <<'YAML'
services:
  postgres:
    image: docker.io/library/postgres:18
    container_name: ls667-postgres
    hostname: postgres
    environment: {POSTGRES_DB: lightstack, POSTGRES_USER: lightstack, POSTGRES_PASSWORD: secret}
    networks: [ls667]
    healthcheck: {test: ["CMD-SHELL", "pg_isready -U lightstack"], interval: 2s, retries: 30}
  memcached:
    image: docker.io/library/memcached:1.6-alpine
    container_name: ls667-memcached
    hostname: memcached
    networks: [ls667]
  lightstack:
    image: localhost/lightstack:ls667
    container_name: ls667-lightstack
    hostname: lightstack
    environment:
      - LIGHTSTACK_DB_URL=postgres://lightstack:secret@postgres:5432/lightstack?sslmode=disable
      - LIGHTSTACK_JWT_SECRET=ls667-host-test-only
      - LIGHTSTACK_ENDPOINT_HOST=lightstack
    volumes: ["/tmp/ls667/lightstack.yaml:/app/config/lightstack.yaml:ro,z"]
    ports: ["127.0.0.1:45357:35357", "127.0.0.1:48774:8774", "127.0.0.1:49696:9696", "127.0.0.1:48776:8776"]
    networks: [ls667]
    depends_on: {postgres: {condition: service_healthy}}
  horizon:
    image: quay.io/openstack.kolla/horizon:2025.2-ubuntu-noble
    container_name: ls667-horizon
    hostname: horizon
    ports: ["8080:80"]
    environment: [KOLLA_INSTALL_TYPE=source, KOLLA_CONFIG_STRATEGY=COPY_ALWAYS, SECRET_KEY=ls667-host-test-only, HORIZON_DEBUG=True, "HORIZON_ALLOWED_HOSTS=*"]
    volumes:
      - /tmp/ls667/horizon-config/config.json:/var/lib/kolla/config_files/config.json:ro,z
      - /tmp/ls667/horizon-config/local_settings:/var/lib/kolla/config_files/local_settings:ro,z
      - /tmp/ls667/horizon-config/apache/ports.conf:/var/lib/kolla/config_files/ports.conf:ro,z
      - /tmp/ls667/horizon-config/apache/horizon-nolist.conf:/var/lib/kolla/config_files/horizon-nolist.conf:ro,z
    networks: [ls667]
    depends_on: [lightstack, memcached]
networks:
  ls667: {name: ls667-network}
YAML
  $ENGINE compose -p ls667 -f /tmp/ls667/compose.yml up -d 2>&1 | tail -4
  cat > /tmp/ls667.env <<'ENV'
export KS=http://127.0.0.1:45357/v3 NOVA=http://127.0.0.1:48774/v2.1 NEUTRON=http://127.0.0.1:49696/v2.0 CINDER=http://127.0.0.1:48776/v3 HZ=http://127.0.0.1:8080 PROJ=00000000-0000-0000-0000-000000000002
sql() { [ -n "$ENGINE" ] && $ENGINE exec ls667-postgres psql -U lightstack -d lightstack -tAc "$1" | grep -v '^INSERT'; }
usage() { curl -s -H "X-Auth-Token: $TOK" -H "OpenStack-API-Version: compute $1" "$NOVA$2"; }
answer() { usage "$1" "$2" | jq -r 'if .badRequest then "400 " + .badRequest.message else "200" end'; }
linkpath() { jq -r "$1 // empty" | sed 's|^.*/v2.1||'; }
usagelines() { [ -n "$ENGINE" ] && $ENGINE logs ls667-lightstack 2>&1 | grep -c '"path":"/v2.1/os-simple-tenant-usage'; }
hview() {
  jar=/tmp/ls667/cookies; rm -f $jar
  curl -s -c $jar -b $jar "$HZ/dashboard/auth/login/" -o /tmp/ls667/login.html
  csrf=$(grep -o 'name="csrfmiddlewaretoken" value="[^"]*"' /tmp/ls667/login.html | head -1 | sed 's/.*value="//; s/"$//')
  region=$(grep -o 'name="region"[^>]*value="[^"]*"' /tmp/ls667/login.html | head -1 | sed 's/.*value="//; s/"$//')
  curl -s -c $jar -b $jar -o /dev/null -e "$HZ/dashboard/auth/login/" --data-urlencode "csrfmiddlewaretoken=$csrf" --data-urlencode "region=$region" --data-urlencode "domain=Default" --data-urlencode "username=admin" --data-urlencode "password=secret" --data-urlencode "next=/dashboard/" "$HZ/dashboard/auth/login/"
  before=$(usagelines)
  curl -s -b $jar -o /tmp/ls667/page.html -m 60 -w "$1 answered %{http_code} in %{time_total}s" "$HZ$1" || printf '%s did not finish within 60 s' "$1"
  during=$(usagelines); sleep 10; after=$(usagelines)
  echo ", usage requests: $((during - before)) during the view, $((after - during)) in the 10 s after"
}
ENV
  printf "export ENGINE='%s'\n" "$ENGINE" >> /tmp/ls667.env
  source /tmp/ls667.env
  for i in $(seq 1 90); do curl -sf -o /dev/null "$KS" && break; sleep 2; done
  TOK=$(curl -si -X POST "$KS/auth/tokens" -H 'Content-Type: application/json' -d '{"auth":{"identity":{"methods":["password"],"password":{"user":{"name":"admin","domain":{"name":"Default"},"password":"secret"}}},"scope":{"project":{"name":"default","domain":{"name":"Default"}}}}}' | awk -F': ' 'tolower($1)=="x-subject-token"{print $2}' | tr -d '\r')
  DAY=$(date -u -d '3 days ago' +%F); WS="${DAY}T00:00:00"; WE="${DAY}T10:00:00"
  ins() { sql "INSERT INTO instances (id, name, project_id, user_id, flavor_id, status, power_state, created_at, launched_at) VALUES (gen_random_uuid(), '$1', '$PROJ', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000010', '$2', 1, now(), $3) RETURNING id"; }
  A=$(ins a ACTIVE "timestamp '$DAY 00:00:00' - interval '2 hours'"); BV=$(ins b ACTIVE "timestamp '$DAY 04:00:00'"); C=$(ins c SHUTOFF "timestamp '$DAY 08:00:00'"); D=$(ins d ERROR NULL); E=$(ins e ACTIVE "timestamp '$DAY 11:00:00'")
  printf "export TOK='%s' WS='%s' WE='%s' WIN='%s' A='%s' BV='%s' C='%s' D='%s' E='%s'\n" "$TOK" "$WS" "$WE" "start=$WS&end=$WE" "$A" "$BV" "$C" "$D" "$E" >> /tmp/ls667.env
  source /tmp/ls667.env
  for i in $(seq 1 90); do [ "$(curl -s -o /dev/null -w '%{http_code}' "$HZ/dashboard/auth/login/")" = 200 ] && break; sleep 2; done
  echo "token ${#TOK} chars; window $WS .. $WE; instances: $A $BV $C $D $E"; curl -s -o /dev/null -w 'horizon login page %{http_code}\n' "$HZ/dashboard/auth/login/"
fi
```

**Pass =**
- The image ID, then the four container names `ls667-postgres`, `ls667-memcached`, `ls667-lightstack`
  and `ls667-horizon`.
- `token 2xx chars` or longer, the window three days back, and five instance UUIDs.
- `horizon login page 200`.

If a UUID is missing, the stack's database was not ready; run §3 and this block again. Podman prints
`HEALTHCHECK is not supported for OCI image format` while it builds; the stack does not use the image's
health check.

---

## 2. Test steps

All in **T1**. Every block sources `/tmp/ls667.env`, so it also works in a fresh shell.

### 2.1 One project's report pages from 2.40 (#667 AC 1, 2, 4, 5; FR-001–FR-008)

The block pages with `limit=1` from the first page, following each page's next link (its path and query),
until a page carries none. It prints the number of requests and the ids in the order they came, and the
three in-window ids sorted for comparison. Then it checks three things:
- the first link keeps the query and points its marker at the page's instance;
- a marker on the last instance gives an empty page;
- the pages' totals add up to the unpaged report's.

```bash
source /tmp/ls667.env
p="/os-simple-tenant-usage/$PROJ?$WIN&limit=1"; n=0; got=""; sum=0
while [ -n "$p" ]; do n=$((n + 1)); page=$(usage 2.40 "$p"); got="$got $(echo "$page" | jq -r '.tenant_usage.server_usages[]?.instance_id' | tr '\n' ' ')"; sum=$(echo "$page" | jq -r --argjson s "$sum" '$s + (.tenant_usage.total_vcpus_usage // 0)'); p=$(echo "$page" | linkpath '.tenant_usage_links[0].href'); done
echo "requests: $n"; echo "paged:  $got"; echo "sorted: $(printf '%s\n' $A $BV $C | sort | tr '\n' ' ')"
usage 2.40 "/os-simple-tenant-usage/$PROJ?$WIN&limit=1" | jq -r '.tenant_usage.server_usages[0].instance_id, .tenant_usage_links[0].href'
LAST=$(printf '%s\n' $A $BV $C | sort | tail -1); usage 2.40 "/os-simple-tenant-usage/$PROJ?$WIN&marker=$LAST" | jq -c .
echo "sum of page vCPU-hours: $sum; unpaged: $(usage 2.40 "/os-simple-tenant-usage/$PROJ?$WIN" | jq -r .tenant_usage.total_vcpus_usage)"
```

**Expect:**
- `requests: 4`: three full pages and an empty one.
- The `paged` ids equal the `sorted` line: each of `A`, `BV`, `C` once, in id order.
- The first page's instance id, then a link ending
  `/v2.1/os-simple-tenant-usage/00000000-…0002?end=…&limit=1&marker=<that id>&start=…`. The window's colons
  are percent-encoded (`%3A`).
- `{"tenant_usage":{}}` for the marker on the last instance.
- `sum of page vCPU-hours: 18; unpaged: 18`.

Before the fix every page held all three instances and named no next link, so Horizon's loop never ended.

### 2.2 The window, the hours and the figures are upstream's (US3; FR-010–FR-016)

The window is `WS`..`WE`. `A` runs through all of it, `BV` from hour 4 and `C` from hour 8. `D` never launched
and `E` launched after the window.

```bash
source /tmp/ls667.env
usage 2.40 "/os-simple-tenant-usage/$PROJ?$WIN" | jq -c '.tenant_usage | {start, stop, total_hours, total_vcpus_usage, total_memory_mb_usage, total_local_gb_usage}'
usage 2.40 "/os-simple-tenant-usage/$PROJ?$WIN" | jq -r '.tenant_usage.server_usages[] | [.name, .hours, .state, .flavor, .vcpus, .memory_mb, .local_gb, .started_at, (.ended_at // "-")] | @tsv' | sort
```

**Expect:**
- First line: `start` = `WS`, `stop` = `WE` (with `.000000`), `total_hours` 18, `total_vcpus_usage` 18,
  `total_memory_mb_usage` 9216, `total_local_gb_usage` 18.
- Then three rows, and no `d` or `e`:
  - `a 10 active m1.tiny 1 512 1 <WS minus 2 h> -`
  - `b 6 active m1.tiny 1 512 1 <WS plus 4 h> -`
  - `c 2 stopped m1.tiny 1 512 1 <WS plus 8 h> -`

Before the fix the window was ignored. Every instance, `d` and `e` included, was listed with hours since
creation, flavor objects, `ACTIVE`/`SHUTOFF`/`ERROR`, and totals of 5, 2560 and 5.

### 2.3 Bad requests are refused with upstream's message (#667 AC 3; FR-003, FR-005, FR-010, FR-020)

Each line prints the status, and for a refusal the message.

```bash
source /tmp/ls667.env
for q in "marker=$(uuidgen)" "marker=not-a-uuid" "limit=-1" "limit=abc" "start=${WS}Z" "start=$WE&end=$WS" "$WIN&foo=1"; do printf '%-44s 2.40: ' "$q"; answer 2.40 "/os-simple-tenant-usage/$PROJ?$q"; done
printf '%-44s 2.75: ' "foo=1"; answer 2.75 "/os-simple-tenant-usage/$PROJ?$WIN&foo=1"
printf '%-44s 2.75: ' "foo=1&bar=2"; answer 2.75 "/os-simple-tenant-usage/$PROJ?$WIN&foo=1&bar=2"
printf '%-44s 2.75: ' "detailed=1 on one project"; answer 2.75 "/os-simple-tenant-usage/$PROJ?$WIN&detailed=1"
printf '%-44s 2.40: ' "limit=5000"; usage 2.40 "/os-simple-tenant-usage/$PROJ?$WIN&limit=5000" | jq -c '[(.tenant_usage.server_usages | length), .tenant_usage_links]'
MU=$(curl -s -X POST "$KS/users" -H "X-Auth-Token: $TOK" -H 'Content-Type: application/json' -d '{"user":{"name":"ls667-member","password":"secret","domain_id":"default"}}' | jq -r '.user.id // empty'); [ -n "$MU" ] || MU=$(curl -s -H "X-Auth-Token: $TOK" "$KS/users?name=ls667-member" | jq -r '.users[0].id')
curl -s -o /dev/null -X PUT -H "X-Auth-Token: $TOK" "$KS/projects/$PROJ/users/$MU/roles/00000000-0000-0000-0000-000000000004"
MT=$(curl -si -X POST "$KS/auth/tokens" -H 'Content-Type: application/json' -d '{"auth":{"identity":{"methods":["password"],"password":{"user":{"name":"ls667-member","domain":{"name":"Default"},"password":"secret"}}},"scope":{"project":{"name":"default","domain":{"name":"Default"}}}}}' | awk -F': ' 'tolower($1)=="x-subject-token"{print $2}' | tr -d '\r')
printf '%-44s 2.40: ' "every-project report, as a member"; curl -s -H "X-Auth-Token: $MT" -H 'OpenStack-API-Version: compute 2.40' "$NOVA/os-simple-tenant-usage?$WIN" | jq -r '(.forbidden.code | tostring) + " " + .forbidden.message'
printf '%-44s 2.40: ' "own project's report, as a member"; curl -s -H "X-Auth-Token: $MT" -H 'OpenStack-API-Version: compute 2.40' "$NOVA/os-simple-tenant-usage/$PROJ?$WIN" | jq -r '.tenant_usage.total_vcpus_usage'
```

**Expect,** in order:

| Request | Answer |
|---|---|
| unknown UUID marker | `400 Marker <uuid> could not be found.` |
| `not-a-uuid` | `400 Marker not-a-uuid could not be found.` |
| `limit=-1` | `400 Invalid input for query parameters limit. Value: -1. '-1' does not match '^[0-9]*$'` |
| `limit=abc` | the same for `abc` |
| `start` with `Z` | `400 Invalid datetime string: Datetime is in invalid format` |
| `start` after `end` | `400 Invalid start time. The start time cannot occur after the end time.` |
| `foo=1` at 2.40 | `200` |
| `foo=1` at 2.75 | `400 Additional properties are not allowed ('foo' was unexpected)` |
| two unknown parameters at 2.75 | `400 … ('bar', 'foo' were unexpected)` |
| `detailed=1` on one project at 2.75 | `400 … ('detailed' was unexpected)` |
| `limit=5000` | `[3,null]`: capped silently, not full, no link |
| every-project report, as a member | `403 Policy doesn't allow os-simple-tenant-usage:index to be performed. Admin role required.` |
| own project's report, as a member | `18` |

The member lines create a user `ls667-member` with the `member` role in `default`, once; a rerun finds it.
Before the fix every refusal line answered `200` with the full report; the member lines answered as they do
now (FR-021: unchanged).

### 2.4 Below 2.40, and an empty window (#667 AC 6; FR-009, FR-018)

```bash
source /tmp/ls667.env
usage 2.39 "/os-simple-tenant-usage/$PROJ?$WIN&limit=1&marker=$(uuidgen)" | jq -c '[(.tenant_usage.server_usages | length), .tenant_usage_links, .tenant_usage.total_vcpus_usage]'
usage 2.1 "/os-simple-tenant-usage/$PROJ?start=2020-01-01T00:00:00&end=2020-01-02T00:00:00"; echo
```

**Expect:**
- `[3,null,18]`: at 2.39, `limit` and `marker` are not read (an unknown marker is not refused), no link,
  the same figures.
- `{"tenant_usage":{}}` for a window with nothing in it, even at 2.1.

### 2.5 The every-project report lists instances only with detailed=1, and links on (FR-007, FR-019)

```bash
source /tmp/ls667.env
usage 2.40 "/os-simple-tenant-usage?$WIN" | jq -c '[.tenant_usages[] | {tenant_id, total_vcpus_usage, listed: has("server_usages")}]'
usage 2.40 "/os-simple-tenant-usage?$WIN&detailed=1" | jq -c '[.tenant_usages[] | {tenant_id, n: (.server_usages | length)}]'
usage 2.40 "/os-simple-tenant-usage?$WIN&detailed=1&limit=1" | jq -r '.tenant_usages_links[0].href'
```

**Expect:**
- `[{"tenant_id":"00000000-0000-0000-0000-000000000002","total_vcpus_usage":18,"listed":false}]`.
- `[{"tenant_id":"00000000-0000-0000-0000-000000000002","n":3}]`.
- A link ending `os-simple-tenant-usage?detailed=1&end=…&limit=1&marker=<first id>&start=…`.

`openstack usage list` sends `detailed=True`, which is not `1`. It gets the first form, as it does from Nova.

### 2.6 Horizon's Overviews load, with a fixed number of usage requests (#667 AC 8; SC-001, SC-002)

`hview` logs in to Horizon as `admin`, opens one page with a 60 s limit, and counts the usage requests in
Lightstack's log during the view and in the 10 s after it.

The second part reads the period the Overview shows from its form. With Horizon's default
`OVERVIEW_DAYS_RANGE = 1` that is yesterday and today, which Horizon asks for as yesterday 00:00 to today
23:59:59 UTC. The block prints the page's vCPU-hours and the API's for that window.

```bash
source /tmp/ls667.env
hview /dashboard/project/; hview /dashboard/admin/
hview /dashboard/project/ >/dev/null; HS=$(grep -o 'name="start" value="[0-9-]*"' /tmp/ls667/page.html | grep -o '[0-9-]*-[0-9-]*'); HE=$(grep -o 'name="end" value="[0-9-]*"' /tmp/ls667/page.html | grep -o '[0-9-]*-[0-9-]*')
echo "horizon $HS .. $HE: $(sed 's/<[^>]*>/ /g' /tmp/ls667/page.html | tr -s ' \n' ' ' | grep -o 'vCPU-Hours: [0-9.]*' | head -1)"; echo "api, same window: $(usage 2.40 "/os-simple-tenant-usage/$PROJ?start=${HS}T00:00:00&end=${HE}T23:59:59" | jq -r '.tenant_usage.total_vcpus_usage')"
```

**Expect:**
- `/dashboard/project/ answered 200 in <a few>s, usage requests: 2 during the view, 0 in the 10 s after`.
- The same for `/dashboard/admin/`.
- `horizon <yesterday> .. <today>: vCPU-Hours: <x>` and `api, same window: <x>`, equal to two decimals,
  give or take the seconds between the two reads.

To look in a browser: `http://<host>:8080/dashboard/`, `admin` / `secret`, domain `Default`. Project →
Overview lists `a`, `b`, `c` and `e`, which run in its period; `d` never launched. Before the fix both pages never
finished: thousands of usage
requests per minute, still arriving after the browser gave up.

### 2.7 A deleted server is reported as terminated, and its id stays a marker (FR-005, FR-016, FR-017)

It comes after every step that reports `BV`: the stack sweeps its record 60 s after the deletion, and 2.8
watches that. The block deletes `BV` through the API, then reads four things:
- its record in `deleted_instances`;
- the report over the window;
- a page after `BV` as marker;
- the record count again.

```bash
source /tmp/ls667.env
curl -s -o /dev/null -w 'delete %{http_code}\n' -X DELETE -H "X-Auth-Token: $TOK" "$NOVA/servers/$BV"
sql "SELECT name, project_id, flavor_name, vcpus, memory_mb, local_gb, launched_at, terminated_at > now() - interval '1 minute' FROM deleted_instances WHERE id = '$BV'"
usage 2.40 "/os-simple-tenant-usage/$PROJ?$WIN" | jq -r '.tenant_usage.server_usages[] | select(.name == "b") | [.state, .hours, .ended_at] | @tsv'
echo "after BV: $(usage 2.40 "/os-simple-tenant-usage/$PROJ?$WIN&marker=$BV" | jq -r '[.tenant_usage.server_usages[]?.instance_id] | join(" ")')"; echo "expected: $(printf '%s\n' $A $C | sort | awk -v m=$BV '$0 > m' | tr '\n' ' ')"
sql "SELECT count(*) FROM instances WHERE id = '$BV'"
```

**Expect:**
- `delete 204`.
- One record: `b|00000000-0000-0000-0000-000000000002|m1.tiny|1|512|1|<WS plus 4 h>|t`.
- `terminated 6 <now, UTC>`. It is still in the window, and its hours stop at `WE`.
- `after BV` equal to `expected`: the ids of `A` and `C` that sort after `BV`. That may be none, which
  prints two empty lines.
- `0`: the instance row is gone.

Before the fix nothing recorded a deleted server, and the report forgot it.

### 2.8 The sweep removes a deleted server's record after the retention (FR-017, Q5)

The stack keeps action records and deleted-instance records for 60 s and sweeps every 5 s. The block waits
75 s, so allow for that.

```bash
source /tmp/ls667.env
echo "waiting 75 s for the retention to pass"; sleep 75
sql "SELECT count(*) FROM deleted_instances WHERE id = '$BV'"
usage 2.40 "/os-simple-tenant-usage/$PROJ?$WIN" | jq -r '[.tenant_usage.server_usages[].name] | join(" ")'
answer 2.40 "/os-simple-tenant-usage/$PROJ?$WIN&marker=$BV"
[ -n "$ENGINE" ] && $ENGINE logs ls667-lightstack 2>&1 | grep -c 'deleted-instance records reclaimed'
```

**Expect:**
- `0`: the record is gone.
- `a` and `c`, in id order, so either way round: `b` is no longer reported.
- `400 Marker <BV> could not be found.`
- `1` or more: the sweep logged the reclaim.

### 2.9 Deleting a project removes what Keystone owns of it and leaves the rest (US7; FR-025–FR-028, FR-031)

The block creates a project through the Identity API and gives it:
- a role assignment and an EC2 credential for `admin`, in the database, and a token of `admin` scoped
  to the project;
- a running server and a network with a port of the `default` project on it, in the database;
- a volume, through the Cinder API with that token, so it has its backing file.

It deletes the project through the Identity API and counts what is left. It tries the project's token,
reads the every-project usage report and the project's own, and deletes the server as administrator
through the compute API. The project's network and volume stay, and their ids go into the env file:
2.10 needs them.

```bash
source /tmp/ls667.env
NP=$(curl -s -X POST "$KS/projects" -H "X-Auth-Token: $TOK" -H 'Content-Type: application/json' -d '{"project":{"name":"ls667-doomed","domain_id":"default"}}' | jq -r .project.id); echo "project $NP"
sql "INSERT INTO role_assignments (user_id, project_id, role_id) VALUES ('00000000-0000-0000-0000-000000000001', '$NP', '00000000-0000-0000-0000-000000000004'); INSERT INTO credentials (user_id, project_id, type, blob) VALUES ('00000000-0000-0000-0000-000000000001', '$NP', 'ec2', '{}')"
NT=$(curl -si -X POST "$KS/auth/tokens" -H 'Content-Type: application/json' -d '{"auth":{"identity":{"methods":["password"],"password":{"user":{"name":"admin","domain":{"name":"Default"},"password":"secret"}}},"scope":{"project":{"id":"'$NP'"}}}}' | awk -F': ' 'tolower($1)=="x-subject-token"{print $2}' | tr -d '\r')
SV=$(sql "INSERT INTO instances (id, name, project_id, user_id, flavor_id, status, power_state, created_at, launched_at) VALUES (gen_random_uuid(), 'doomed', '$NP', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000010', 'ACTIVE', 1, now(), now() - interval '1 hour') RETURNING id"); NN=$(sql "INSERT INTO networks (id, name, project_id, shared) VALUES (gen_random_uuid(), 'doomed-net', '$NP', true) RETURNING id"); OP=$(sql "INSERT INTO ports (id, network_id, project_id) VALUES (gen_random_uuid(), '$NN', '$PROJ') RETURNING id")
NV=$(curl -s -X POST "$CINDER/volumes" -H "X-Auth-Token: $NT" -H 'Content-Type: application/json' -d '{"volume":{"name":"doomed-vol","size":1}}' | jq -r .volume.id); printf "export NP='%s' NN='%s' OP='%s' NV='%s'\n" "$NP" "$NN" "$OP" "$NV" >> /tmp/ls667.env
curl -s -o /dev/null -w 'delete project %{http_code}\n' -X DELETE -H "X-Auth-Token: $TOK" "$KS/projects/$NP"
sql "SELECT 'project ' || (SELECT count(*) FROM projects WHERE id = '$NP') || ', role assignments ' || (SELECT count(*) FROM role_assignments WHERE project_id = '$NP') || ', credentials ' || (SELECT count(*) FROM credentials WHERE project_id = '$NP') || ' | server ' || (SELECT count(*) FROM instances WHERE id = '$SV') || ', network ' || (SELECT count(*) FROM networks WHERE id = '$NN') || ', default''s port on it ' || (SELECT count(*) FROM ports WHERE id = '$OP') || ', volume ' || (SELECT count(*) FROM volumes WHERE id = '$NV')"
curl -s -o /dev/null -w "the deleted project's token %{http_code}\n" -H "X-Auth-Token: $NT" "$NOVA/servers"
W="start=$(date -u -d '-2 hours' +%Y-%m-%dT%H:%M:%S)&end=$(date -u -d '+1 hour' +%Y-%m-%dT%H:%M:%S)"; usage 2.40 "/os-simple-tenant-usage?$W&detailed=1" | jq -c --arg p "$NP" '[.tenant_usages[] | select(.tenant_id == $p) | {tenant_id, servers: [.server_usages[].name]}]'; usage 2.40 "/os-simple-tenant-usage/$NP?$W" | jq -c '[.tenant_usage.server_usages[]?.name]'
curl -s -o /dev/null -w 'delete server %{http_code}\n' -X DELETE -H "X-Auth-Token: $TOK" "$NOVA/servers/$SV"
echo "deleted-instance record: $(sql "SELECT count(*) FROM deleted_instances WHERE id = '$SV'"); server rows: $(sql "SELECT count(*) FROM instances WHERE id = '$SV'")"
```

**Expect:**
- `project <uuid>`, `delete project 204`.
- `project 0, role assignments 0, credentials 0 | server 1, network 1, default's port on it 1, volume 1`:
  Keystone's rows go with the project, the services' rows stay, and another project's port too.
- `the deleted project's token 401`: it no longer validates, as upstream's.
- `[{"tenant_id":"<the project>","servers":["doomed"]}]` and `["doomed"]`: its usage is still reported,
  in the every-project report and in its own.
- `delete server 204`.
- `deleted-instance record: 1; server rows: 0`.

Before the fix the right-hand counts were all `0`. Deleting the project had removed the server, the network,
the `default` project's port on it and the volume. The usage was gone too, and the server could no longer
be deleted through the API (`404`).

### 2.10 Rolling the release back is refused while a deleted project's resources exist (FR-027, FR-029)

The block runs `lightstack-migrate down` in the Lightstack container against the stack's database, while
2.9's network and volume of the deleted project are still there. Then, as `docs/UPGRADING.md` tells an
operator to, it:
1. marks the database clean again with `force 2`;
2. deletes the deleted project's resources as administrator through their APIs, by id: the `default`
   project's port on the network, the network, the volume;
3. rolls back and re-applies.

It prints the foreign keys to `projects` at each stage: 2 while the release is applied (`role_assignments`,
`credentials`), 18 once it is rolled back. Run it last: the rollback removes `deleted_instances`, and the
re-apply brings it back empty.

```bash
source /tmp/ls667.env
fks() { sql "SELECT count(*) FROM pg_constraint WHERE confrelid = 'projects'::regclass AND contype = 'f'"; }
lsm() { [ -n "$ENGINE" ] && $ENGINE exec ls667-lightstack sh -c "echo yes | /app/lightstack-migrate $1 -config /app/config/lightstack.yaml -migrations /app/migrations $2" </dev/null 2>&1 | grep -vE 'WARNING|"level"' | tail -1; }
echo "foreign keys to projects: $(fks)"; lsm down; $ENGINE exec ls667-lightstack /app/lightstack-migrate status -config /app/config/lightstack.yaml -migrations /app/migrations </dev/null 2>&1 | grep -E 'Version|Status:'
lsm force 2; curl -s -o /dev/null -w 'delete port %{http_code}\n' -X DELETE -H "X-Auth-Token: $TOK" "$NEUTRON/ports/$OP"; curl -s -o /dev/null -w 'delete network %{http_code}\n' -X DELETE -H "X-Auth-Token: $TOK" "$NEUTRON/networks/$NN"; curl -s -o /dev/null -w 'delete volume %{http_code}\n' -X DELETE -H "X-Auth-Token: $TOK" "$CINDER/volumes/$NV"
lsm down; echo "foreign keys to projects after down: $(fks)"; lsm up; echo "foreign keys to projects after up: $(fks)"
```

**Expect:**
- `foreign keys to projects: 2`.
- A refusal naming `insert or update on table … violates foreign key constraint "…_project_id_fkey"`.
- `Current Version: 1` and `Status: DIRTY (manual intervention required)`: nothing changed, but the
  migrator marked the attempt.
- `Version forced to 2`.
- `delete port 204`, `delete network 204`, `delete volume 204`: an administrator reaches a deleted
  project's resources by id.
- `Migration rolled back successfully`, `foreign keys to projects after down: 18`.
- `Migrations applied successfully`, `foreign keys to projects after up: 2`.

---

## 3. Teardown steps

The block takes the stack down, removes the `localhost/lightstack:ls667` tag, and removes every image the run added
(compared with the list §1 recorded). It
then checks that the ports are free and deletes the run's files. It may run again: what is already gone is
skipped.

```bash
[ -f /tmp/ls667.env ] && source /tmp/ls667.env
ENGINE=${ENGINE:-$(command -v podman || command -v docker)}
[ -n "$ENGINE" ] && [ -f /tmp/ls667/compose.yml ] && $ENGINE compose -p ls667 -f /tmp/ls667/compose.yml down -v >/dev/null 2>&1
[ -n "$ENGINE" ] && $ENGINE ps -a --format '{{.Names}}' | grep '^ls667-' | xargs -r $ENGINE rm -f
[ -n "$ENGINE" ] && $ENGINE network rm ls667-network >/dev/null 2>&1
[ -n "$ENGINE" ] && $ENGINE rmi localhost/lightstack:ls667 >/dev/null 2>&1
[ -n "$ENGINE" ] && [ -s /tmp/ls667-images-before ] && $ENGINE images -q --no-trunc | sort -u | grep -vxF -f /tmp/ls667-images-before | xargs -r $ENGINE rmi -f
sleep 2; ss -lnt | grep -cE ':(45357|48774|48776|49696|8080) '
rm -rf /tmp/ls667; rm -f /tmp/ls667.env /tmp/ls667-images-before
```

**Pass =** the image removals, if any, then `0`: no port the run used is still taken.

---

## Troubleshooting

- **§1 prints no instance UUIDs**: the database was not ready when the seed ran. Run §3, then §1 again; or
  check `$ENGINE logs ls667-lightstack | tail`.
- **`horizon login page` is not `200`**: the kolla image needs a minute on first start. Check
  `$ENGINE logs ls667-horizon | tail`, then `curl -s -o /dev/null -w '%{http_code}\n'
  http://127.0.0.1:8080/dashboard/auth/login/`.
- **2.6 says `0 during the view`**: the login failed. `hview` posts the form's region, domain `Default`,
  `admin`/`secret`; read `/tmp/ls667/login.html` for the form's fields.
- **2.6's Horizon and API vCPU-hours differ by more than a few hundredths**: the block reads Horizon's period
  from the page's form. If `HS` or `HE` is empty, the page was not the Overview; open `/tmp/ls667/page.html`.
- **A step answers `401`**: the token is older than 24 hours. Rerun the `TOK=` line of §1 and its `printf`.
- **2.10's first `down` succeeds**: nothing of a deleted project was left. 2.9 must run before it; run §3
  and the runbook again from §1.
- **2.10 leaves the database dirty**: run its last two lines again; `force 2` is safe while the schema is the
  release's.

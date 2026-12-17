# Host testing guide — SPEC-038 Image API per OpenStack release (Glance on `local,s3`, one host)

Validates cloud-storage#678 on one host, with real clients and a real second store: the `api_version`
switch changes what the Image API presents, on the same database, in both directions. Under `actual`
(2026.2 Hibiscus): 19 versions with `v2.18` CURRENT, cache clean/prune/nodes, `?prefer=` on download.
Under `previous` (2026.1 Gazpacho): 18 versions with `v2.17` CURRENT, none of those. Under both: the
cache and discovery at upstream's paths, a `web-download` that really fetches under upstream's filter,
and an image a stopped process left mid-write ending `killed` (SC-001–SC-008).

Run all commands from the repo root, top to bottom: §0, §1, §2, §3. Shell **T1** runs everything; the
server and the RGW container run detached.

The run builds the branch into `/tmp/ls678h/ls678-srv` and starts it on its own SQLite database,
`/tmp/ls678h/ls.db`, with the state root on `/tmp/ls678h/state`:
- **Glance** stores on `local,s3`: the node's image directory first, then a Ceph RGW (S3) bucket served
  by a `quay.io/ceph/demo:latest-squid` container, `ls678-rgw`, on host port `48080`. Nova, Neutron and
  Cinder run in stub mode. No root needed.
- **Ports:** Lightstack's defaults (Keystone `35357`, Nova `8774`, Neutron `9696`, Cinder `8776`,
  Glance `9292`, metadata `8775`) and `48080`. The clients follow the service catalog, which names
  Lightstack's ports, so §1 refuses to start while any of them is taken.
- **The switch:** `lsstart <value>` stops the server and starts it again with
  `LIGHTSTACK_API_VERSION=<value>` on the same database and stores.
- **Fixture:** a second user, `ls678-alice`, with the `member` role in `default`.

To start over, run §3 first.

| Validates                                                                                                     | Proved in |
|---------------------------------------------------------------------------------------------------------------|-----------|
| US1, FR-001–FR-003, SC-002: the version documents under `actual`                                              | 2.1       |
| US5, FR-012, FR-013, SC-007: cache and discovery at upstream's paths, the old paths, `openstack cached image` | 2.2       |
| US2, FR-004–FR-006, SC-003: clean, prune, nodes under `actual`, a member refused                              | 2.3       |
| US3, FR-008, FR-009, SC-004: `prefer` reads the named store first across `local,s3`; an unknown store `400`   | 2.4       |
| US6, FR-014, FR-015, FR-021, FR-022, SC-006: a real `web-download`, the filter's refusals, `import_from`      | 2.5       |
| US4, FR-011, FR-020, SC-005: a client that cuts an upload short; a process killed mid-upload → `killed`       | 2.6       |
| The switch → `previous`: versions, the cache `POST`s `405`, nodes `404`, `prefer` ignored                     | 2.7       |
| FR-018, SC-008: the Glance contract tests and `test/quick_test.sh` under each value                           | 2.8       |

Not host-tested here, each covered by the unit tests named:
- **Both database backends.** The run uses SQLite; every unit test runs on PostgreSQL and SQLite.
- **Prune over the 10 GiB maximum, and two prunes at once.** `TestCacheMaintenance` (sizes are seeded;
  the host would need 10 GiB of cached images).
- **A fetch longer than the server's write deadline (FR-021).** `TestWebDownloadOutlastsTheWriteDeadline`.
- **The cap without `Content-Length`, a short body, a gzip source, redirects to loopback, an encoded IP
  and `0.0.0.0`.** `TestWebDownload`, `TestImportFilter*`.
- **The `400` a disconnected client is answered with.** `TestUploadDisconnect`: the client is gone, so
  only the server log could show it.

---

## 0. Prerequisites

One block; it needs no root. It needs:
- `go`, the version `go.mod` names: builds the branch and runs the contract tests (2.8).
- `podman` or `docker`: runs the Ceph RGW container (either one; the blocks use whichever is present).
- `curl` (7.84 or newer, for `%header{}`), `jq`, `md5sum`: the client side.
- `openstack` (python-openstackclient 7.0.0 or newer: the `cached image` commands): 2.2.
- `ss`, `sed`, `grep`, `awk`, `pgrep`, `pkill`, `head`: setup, the switch and teardown.
- Internet access from the host: pulling `quay.io/ceph/demo:latest-squid` (§1.1, unless already
  present) and the real `web-download` in 2.5.

```bash
missing=0
for t in go curl jq md5sum openstack ss sed grep awk pgrep pkill head; do command -v $t >/dev/null || { echo "MISSING: $t"; missing=1; }; done
command -v podman >/dev/null || command -v docker >/dev/null || { echo "MISSING: podman or docker"; missing=1; }
command -v go >/dev/null && echo "go: $(go env GOVERSION), go.mod wants $(awk '/^go /{print $2}' go.mod)"
command -v curl >/dev/null && curl --version | head -1
command -v jq >/dev/null && jq --version
command -v openstack >/dev/null && openstack --version
command -v podman >/dev/null && podman --version || { command -v docker >/dev/null && docker --version; }
[ "$missing" = 0 ] && echo "PREREQS OK" || echo "PREREQS FAILED: install the missing tools above, then re-run"
```

**Pass =** `PREREQS OK`, no `MISSING:` line, `go` at least the version `go.mod` wants, `curl` 7.84 or
newer, `openstack` 7.0.0 or newer.

Install anything reported missing yourself before going on; this runbook installs nothing.

---

## 1. Setup steps

**Shell T1** — keep it for the whole run.

### 1.1 The S3 store: Ceph RGW

Starts `ls678-rgw` from `quay.io/ceph/demo:latest-squid`, as the repo's RGW fixture does
(`deployments/docker-compose.rgw-test.yml`): the demo creates the user `lightstack` with the fixed keys
below and the bucket `images`. The hostname must be `rgw`, the `RGW_NAME` the demo's bucket step calls.
The block waits until the bucket exists and the S3 port answers, at most four minutes.

```bash
ENG=$(command -v podman || command -v docker)
if ss -lnt | grep -qE ':(35357|8774|9696|8776|9292|8775|48080) '; then
  echo "STOP: port 35357, 8774, 9696, 8776, 9292, 8775 or 48080 is taken (ss -lnt shows which); stop that service, then re-run this block"
elif $ENG container exists ls678-rgw 2>/dev/null || [ -n "$($ENG ps -aq --filter 'name=^ls678-rgw$' 2>/dev/null)" ]; then
  echo "STOP: the container ls678-rgw from an earlier run exists; run §3, then re-run this block"
else
  $ENG run -d --name ls678-rgw --hostname rgw -e MON_IP=127.0.0.1 -e CEPH_PUBLIC_NETWORK=0.0.0.0/0 -e NETWORK_AUTO_DETECT=4 -e RGW_NAME=rgw -e CEPH_DEMO_UID=lightstack -e CEPH_DEMO_ACCESS_KEY=ls678access -e CEPH_DEMO_SECRET_KEY=ls678secret -e CEPH_DEMO_BUCKET=images -p 48080:8080 quay.io/ceph/demo:latest-squid >/dev/null
  for i in $(seq 1 48); do $ENG exec ls678-rgw radosgw-admin bucket list 2>/dev/null | grep -q '"images"' && curl -s -o /dev/null http://127.0.0.1:48080/ && break; sleep 5; done
  $ENG exec ls678-rgw radosgw-admin bucket list 2>/dev/null | grep -q '"images"' && [ "$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:48080/ )" = 200 ] && echo "RGW READY" || { echo "RGW NOT READY"; $ENG logs ls678-rgw 2>&1 | tail -5; }
fi
```

**Pass =** `RGW READY` (usually within 30 seconds).

### 1.2 Lightstack on `local,s3`

The block refuses while an `ls678-srv` from an earlier run is still running. Then it:
1. builds the branch into `/tmp/ls678h/ls678-srv` (the short name matters: `pkill -x` matches at most
   15 characters of a process name);
2. writes `/tmp/ls678h/ls.yaml`, the branch's `config/lightstack.yaml` with the SQLite database, the
   state root, Cinder in stub mode and Glance on `local,s3` with bucket `images` at
   `http://127.0.0.1:48080`; the S3 keys go to the server's environment;
3. writes `/tmp/ls678h/env`, which every later block sources: `K`, `G`, the seeded ids and the helpers
   below;
4. starts the server under `actual` and creates `ls678-alice`.

| Helper                       | Does                                                                                                 |
|------------------------------|------------------------------------------------------------------------------------------------------|
| `lsstart <value>` / `lsstop` | (re)start the server with `LIGHTSTACK_API_VERSION=<value>` / stop it; prints its `API version:` line |
| `admin` / `alice`            | a token for `admin` / `ls678-alice`, scoped to `default`                                             |
| `st <token> <method> <path>` | the status of `<method> $G<path>`, then its `Allow` header if any                                    |
| `mkimg <token> <name>`       | create a private raw/bare image through the API; prints its id                                       |
| `put <token> <id> <file>`    | upload `<file>` as the image's data; prints the status                                               |
| `status <token> <id>`        | the image's `status`                                                                                 |
| `osc …`                      | `openstack` against this server as `admin`, ignoring any `OS_*` or `clouds.yaml` of yours            |

```bash
if pgrep -x ls678-srv >/dev/null; then
  echo "STOP: ls678-srv from an earlier run is still running; run §3, then §1.1 and this block"
else
  rm -rf /tmp/ls678h; mkdir -p /tmp/ls678h/state
  go build -o /tmp/ls678h/ls678-srv ./cmd/lightstack && echo "BUILT /tmp/ls678h/ls678-srv"
  sed -e 's|^. state_path: .*|state_path: /tmp/ls678h/state|' -e 's|^  url: "postgres://.*|  url: "sqlite:///tmp/ls678h/ls.db"|' -e 's|^  storage_mode: local  # "stub", "local", "rbd", or "local,rbd"|  storage_mode: stub|' -e 's|^  storage_mode: local  # "stub", "local", "rbd", "s3".*|  storage_mode: "local,s3"|' -e 's|^  s3_bucket: ""|  s3_bucket: "images"|' -e 's|^  s3_endpoint: ""|  s3_endpoint: "http://127.0.0.1:48080"|' config/lightstack.yaml > /tmp/ls678h/ls.yaml
  grep -cE '^state_path: /tmp/ls678h/state|sqlite:///tmp/ls678h/ls.db|^  storage_mode: stub$|^  storage_mode: "local,s3"$|s3_bucket: "images"|s3_endpoint: "http://127.0.0.1:48080"' /tmp/ls678h/ls.yaml
  cat > /tmp/ls678h/env <<'EOF'
export K=http://localhost:35357/v3 G=http://localhost:9292/v2
D=/tmp/ls678h
PROJECT_ID=00000000-0000-0000-0000-000000000002
ZERO=00000000-0000-0000-0000-00000000abcd
lsstop() { pkill -x ls678-srv; for i in $(seq 1 40); do pgrep -x ls678-srv >/dev/null || return 0; sleep 0.25; done; echo "ls678-srv DID NOT STOP"; }
lsstart() { lsstop; (AWS_ACCESS_KEY_ID=ls678access AWS_SECRET_ACCESS_KEY=ls678secret LIGHTSTACK_API_VERSION=$1 nohup $D/ls678-srv --config $D/ls.yaml >> $D/server.log 2>&1 &); for i in $(seq 1 60); do curl -s -o /dev/null http://localhost:9292/ && break; sleep 0.5; done; if pgrep -x ls678-srv >/dev/null; then grep -o 'API version: .*' $D/server.log | tail -1; else echo "SERVER DID NOT START, see $D/server.log"; tail -5 $D/server.log; fi; }
tok() { curl -si $K/auth/tokens -H 'Content-Type: application/json' -d '{"auth":{"identity":{"methods":["password"],"password":{"user":{"name":"'"$1"'","domain":{"id":"default"},"password":"'"$2"'"}}},"scope":{"project":{"name":"default","domain":{"id":"default"}}}}}' | awk 'tolower($1)=="x-subject-token:"{print $2}' | tr -d '\r'; }
admin() { tok admin secret; }
alice() { tok ls678-alice Ls678-alice-pw; }
st() { curl -s -o /dev/null -w '%{http_code} %header{allow}\n' -X $2 -H "X-Auth-Token: $1" "$G$3"; }
mkimg() { curl -s -X POST -H "X-Auth-Token: $1" -H 'Content-Type: application/json' $G/images -d '{"name":"'"$2"'","disk_format":"raw","container_format":"bare"}' | jq -r .id; }
put() { curl -s -o /dev/null -w '%{http_code}\n' -X PUT -H "X-Auth-Token: $1" -H 'Content-Type: application/octet-stream' --data-binary @$3 $G/images/$2/file; }
status() { curl -s -H "X-Auth-Token: $1" $G/images/$2 | jq -r .status; }
osc() { env -i PATH=$PATH HOME=$HOME OS_AUTH_URL=$K OS_IDENTITY_API_VERSION=3 OS_USERNAME=admin OS_PASSWORD=secret OS_PROJECT_NAME=default OS_USER_DOMAIN_NAME=Default OS_PROJECT_DOMAIN_NAME=Default openstack "$@"; }
EOF
  . /tmp/ls678h/env
  lsstart actual
  T=$(admin)
  DOM=$(curl -s $K/users/00000000-0000-0000-0000-000000000001 -H "X-Auth-Token: $T" | jq -r .user.domain_id)
  ALICE_ID=$(curl -s $K/users -H "X-Auth-Token: $T" -H 'Content-Type: application/json' -d '{"user":{"name":"ls678-alice","password":"Ls678-alice-pw","domain_id":"'"$DOM"'","default_project_id":"'"$PROJECT_ID"'"}}' | jq -r .user.id)
  MEMBER=$(curl -s "$K/roles?name=member" -H "X-Auth-Token: $T" | jq -r '.roles[0].id')
  curl -s -o /dev/null -w 'member role: %{http_code}\n' -X PUT $K/projects/$PROJECT_ID/users/$ALICE_ID/roles/$MEMBER -H "X-Auth-Token: $T"
  grep -a 'Glance initialized' $D/server.log | tail -1
fi
```

**Pass =**
- `BUILT /tmp/ls678h/ls678-srv`, then `6` (every edited configuration line found);
- `API version: actual (OpenStack 2026.2 Hibiscus)`;
- `member role: 204`;
- a line ending `Glance initialized in local,s3 mode`.

---

## 2. Test steps

All in **T1**. Each block sources `/tmp/ls678h/env` first, so T1 may also be a new shell in the repo
root. 2.1–2.6 run under `actual`, 2.7 switches to `previous`, 2.8 runs both. Run them in order.

### 2.1 The version documents, under `actual`

```bash
. /tmp/ls678h/env
curl -s http://localhost:9292/ | jq -c '[.versions[] | [.id, .status]]'
curl -s http://localhost:9292/ | jq '.versions | length'
curl -s http://localhost:9292/v2 | jq -c '.version | [.id, .status]'
```

**Expect:**
- `[["v2.18","CURRENT"],["v2.17","SUPPORTED"],["v2.16","SUPPORTED"], … ,["v2.0","SUPPORTED"]]`: `v2.18`
  CURRENT first, then `v2.17` down to `v2.0`, all SUPPORTED;
- `19`;
- `["v2.18","CURRENT"]`.

### 2.2 Cache and discovery at upstream's paths, the old paths, the OpenStack CLI

The block uploads a small image, drives the cache with `openstack cached image …`, reads discovery,
and calls every old path.

```bash
. /tmp/ls678h/env
T=$(admin); head -c 4096 /dev/urandom > $D/small.bin; I=$(mkimg $T cache-me); echo "upload: $(put $T $I $D/small.bin)"
osc cached image queue $I && echo "queue OK"
osc cached image list -f json | jq -c '.[] | {ID, State, Hits}'
curl -s -H "X-Auth-Token: $T" $G/cache | jq -c '(.cached_images[0] | {hits, last_accessed: (.last_accessed|type)}), {queued: .queued_images}'
osc cached image delete $I && echo "delete OK"; osc cached image queue $I; osc cached image clear && echo "clear OK"; osc cached image list -f json | jq length
curl -s -H "X-Auth-Token: $T" $G/info/import | jq -c '."import-methods".value'
curl -s -H "X-Auth-Token: $T" $G/info/stores | jq -c '[.stores[] | [.id, .default]]'
curl -s -H "X-Auth-Token: $T" $G/info/stores/detail | jq -c '[.stores[] | [.id, .type, .weight]]'
echo "alice detail: $(st $(alice) GET /info/stores/detail)"
echo "GET /cache/images: $(st $T GET /cache/images)"
echo "GET /stores: $(st $T GET /stores)  GET /stores/info: $(st $T GET /stores/info)"
echo "GET /images/{id}/import: $(st $T GET /images/$I/import)"
echo "POST /images/{id}/stage: $(st $T POST /images/$I/stage)"
```

**Expect:**
- `upload: 204`, `queue OK`;
- one line `{"ID":"<I>","State":"cached","Hits":0}`;
- `{"hits":0,"last_accessed":"number"}` and `{"queued":[]}`: the times are epoch seconds, the queue is
  empty;
- `delete OK`, `clear OK`, then `0`;
- `["glance-direct","web-download"]`;
- `[["local","true"],["s3",null]]`: the stores in the order of `local,s3`, the first marked default
  with the string `"true"`;
- `[["local","file",0],["s3","s3",0]]`;
- `alice detail: 403`;
- `GET /cache/images: 405` with `Allow` naming `PUT` and `DELETE` (in either order);
- `GET /stores: 404`, `GET /stores/info: 404`;
- `GET /images/{id}/import: 405 POST`, `POST /images/{id}/stage: 405 PUT`.

### 2.3 Cache maintenance, under `actual`

```bash
. /tmp/ls678h/env
T=$(admin); A=$(alice)
curl -s -o $D/body -w 'clean %{http_code} ' -X POST -H "X-Auth-Token: $T" $G/cache/clean; wc -c < $D/body
curl -s -w ' prune %{http_code}\n' -X POST -H "X-Auth-Token: $T" $G/cache/prune
curl -s -o $D/body -w 'nodes %{http_code} ' -H "X-Auth-Token: $T" $G/cache/nodes/$ZERO; jq -r '.. | .message? // empty' $D/body | head -1
echo "alice: clean $(st $A POST /cache/clean) prune $(st $A POST /cache/prune) nodes $(st $A GET /cache/nodes/$ZERO)"
echo "other methods: $(st $T PUT /cache/clean) / $(st $T POST /cache/nodes/$ZERO)"
```

**Expect:**
- `clean 200 0`: no body;
- `{"total_bytes_pruned":0,"total_files_pruned":0} prune 200` (the cache holds far less than 10 GiB);
- `nodes 409 Centralized caching is not enabled`;
- `alice: clean 403 prune 403 nodes 403`;
- `other methods: 405 POST / 405 GET`.

### 2.4 `prefer` across `local,s3`, under `actual`

An upload lands in the node's image directory and is replicated to the RGW bucket. The block then
overwrites the local copy with zeros of the same size, so the two stores hold different bytes, and
downloads with and without `prefer`.

```bash
. /tmp/ls678h/env
T=$(admin); head -c 65536 /dev/urandom > $D/orig.bin; P=$(mkimg $T prefer-me); echo "P=$P" >> $D/env; echo "upload: $(put $T $P $D/orig.bin)"
head -c 65536 /dev/zero > $D/state/images/image-$P.raw
echo "original $(md5sum < $D/orig.bin | cut -c1-32)"; echo "zeros    $(head -c 65536 /dev/zero | md5sum | cut -c1-32)"
for q in "" "?prefer=local" "?prefer=s3" "?prefer=%20s3%20,local" "?prefer=swift"; do code=$(curl -s -o $D/dl -w '%{http_code}' -H "X-Auth-Token: $T" "$G/images/$P/file$q"); echo "file$q -> $code $(md5sum < $D/dl | cut -c1-32)"; done
```

**Expect:**
- `upload: 204`;
- `file -> 200` and `file?prefer=local -> 200` with the **zeros** checksum: the default order reads the
  local store;
- `file?prefer=s3 -> 200` and `file?prefer=%20s3%20,local -> 200` with the **original** checksum: the
  named store, read from RGW, first;
- `file?prefer=swift -> 400` (its body is `Store 'swift' is not configured.`).

### 2.5 `web-download`, the filter, `import_from`

The first import fetches cirros 0.6.2 from the internet; skip that line on a host without internet
access. The others must be refused before anything is fetched.

```bash
. /tmp/ls678h/env
T=$(admin); W=$(curl -s -X POST -H "X-Auth-Token: $T" -H 'Content-Type: application/json' $G/images -d '{"name":"wd","disk_format":"qcow2","container_format":"bare"}' | jq -r .id)
curl -s -o /dev/null -w 'cirros: %{http_code} after %{time_total}s\n' -X POST -H "X-Auth-Token: $T" -H 'Content-Type: application/json' $G/images/$W/import -d '{"method":{"name":"web-download","uri":"https://download.cirros-cloud.net/0.6.2/cirros-0.6.2-x86_64-disk.img"}}'
curl -s -H "X-Auth-Token: $T" $G/images/$W | jq -c '{status, size}'
R=$(mkimg $T refused)
for u in 'http://127.0.0.1/x' 'http://2130706433/x' 'http://0.0.0.0/x' 'http://169.254.169.254/latest/meta-data' 'ftp://example.com/x' ; do curl -s -o $D/body -w "%{http_code} " -X POST -H "X-Auth-Token: $T" -H 'Content-Type: application/json' $G/images/$R/import -d '{"method":{"name":"web-download","uri":"'"$u"'"}}'; jq -r '.. | .message? // empty' $D/body | head -1; done
echo "still: $(status $T $R)"
curl -s -o $D/body -w '%{http_code} ' -X POST -H "X-Auth-Token: $T" -H 'Content-Type: application/json' $G/tasks -d '{"type":"import","input":{"import_from":"file:///etc/passwd"}}'; jq -r '.. | .message? // empty' $D/body | head -1
```

**Expect:**
- `cirros: 202 after` some seconds, up to about a minute: the answer comes once the fetch has ended and
  the stored copy has been written to both stores;
- `{"status":"active","size":117440512}`: in `local,s3` the stored image is normalized to raw, as an
  upload is;
- five lines, each `400 URI for web-download does not pass filtering: <uri>`;
- `still: queued`;
- `400 File based imports are not allowed. Please use a non-local source of image data.`

### 2.6 An upload cut short, and a process killed mid-upload

First a client gives up mid-upload (`curl --max-time 2` on a slow stream): the image returns to `queued`.
Then the server itself is killed (`SIGKILL`) mid-upload and restarted on the same database: the image
waits in `saving` until the dead process's liveness goes stale (60 seconds), and the next sweep pass sets
it `killed`. The block polls for up to three minutes.

```bash
. /tmp/ls678h/env
T=$(admin); C=$(mkimg $T cut-me)
head -c 50000000 /dev/zero | curl -s -o /dev/null --max-time 2 --limit-rate 1M -X PUT -H "X-Auth-Token: $T" -H 'Content-Type: application/octet-stream' -T - $G/images/$C/file; sleep 2; echo "client cut: $(status $T $C)"
H=$(mkimg $T halfway); echo "H=$H" >> $D/env
(head -c 200000000 /dev/zero | curl -s -o /dev/null --limit-rate 1M -X PUT -H "X-Auth-Token: $T" -H 'Content-Type: application/octet-stream' -T - $G/images/$H/file &); sleep 3; echo "during: $(status $T $H)"
pkill -9 -x ls678-srv; sleep 1; lsstart actual; T=$(admin); echo "after restart: $(status $T $H)"
for i in $(seq 1 36); do [ "$(status $T $H)" = killed ] && break; sleep 5; done; echo "after the sweep: $(status $T $H)"
echo "upload to it: $(put $T $H $D/small.bin)"; echo "files before delete: $(ls $D/state/images | grep -c $H)"
curl -s -o /dev/null -w 'delete: %{http_code}\n' -X DELETE -H "X-Auth-Token: $T" $G/images/$H; echo "files after delete: $(ls $D/state/images | grep -c $H)"
```

**Expect:**
- `client cut: queued`;
- `during: saving`;
- `API version: actual (OpenStack 2026.2 Hibiscus)`, then `after restart: saving` (the dead process's heartbeat is
  still fresh);
- `after the sweep: killed`, within about two minutes of the kill;
- `upload to it: 409`;
- `files before delete: 1` (the partial `.upload` file), `delete: 204`, `files after delete: 0`.

### 2.7 The switch to `previous`

Same database and stores. `P` from 2.4 still holds zeros locally and the original in RGW.

```bash
. /tmp/ls678h/env
lsstart previous; T=$(admin)
curl -s http://localhost:9292/ | jq -c '[.versions[] | select(.status == "CURRENT") | .id], (.versions | length), (.versions | map(.id) | index("v2.17"))'
curl -s http://localhost:9292/v2 | jq -c '.version | [.id, .status]'
echo "POST /cache/clean: $(st $T POST /cache/clean)  POST /cache/prune: $(st $T POST /cache/prune)"
echo "GET /cache/nodes: $(st $T GET /cache/nodes/$ZERO)"
for q in "?prefer=s3" "?prefer=swift"; do code=$(curl -s -o $D/dl -w '%{http_code}' -H "X-Auth-Token: $T" "$G/images/$P/file$q"); echo "file$q -> $code $(md5sum < $D/dl | cut -c1-32)"; done
echo "GET /info/stores: $(st $T GET /info/stores)  POST stage: $(st $T POST /images/$P/stage)"
```

**Expect:**
- `API version: previous (OpenStack 2026.1 Gazpacho)`;
- `["v2.17"]`, `18`, `9`: one CURRENT, `v2.17`, tenth in the list (index 9, after `v2.8`);
- `["v2.17","CURRENT"]`;
- `POST /cache/clean: 405` and `POST /cache/prune: 405`, each `Allow` naming `PUT` and `DELETE` (either
  order);
- `GET /cache/nodes: 404`;
- `file?prefer=s3 -> 200` and `file?prefer=swift -> 200`, both with the **zeros** checksum from 2.4:
  `prefer` is ignored;
- `GET /info/stores: 200`, `POST stage: 405 PUT` (the moved paths hold under both values).

### 2.8 Contract tests and the quick suite, under each value

The suites read the expected behaviour from `LIGHTSTACK_API_VERSION`. The block restarts the server with
each value; the Glance contract tests upload and delete their own images.

```bash
. /tmp/ls678h/env
for val in actual previous; do lsstart $val; LIGHTSTACK_API_VERSION=$val go test -count=1 ./test/contract/glance/ 2>&1 | tail -1; LIGHTSTACK_API_VERSION=$val go test -count=1 ./test/contract/ -run TestVersionDocumentsServeTheSelectedRelease 2>&1 | tail -1; LIGHTSTACK_API_VERSION=$val ./test/quick_test.sh 2>&1 | grep -E 'Total (Passed|Failed)'; done
```

**Expect,** for each value:
- its `API version:` line;
- `ok  	github.com/cobaltcore-dev/lightstack/test/contract/glance`;
- `ok  	github.com/cobaltcore-dev/lightstack/test/contract`;
- `Total Passed: 23` and `Total Failed: 0`.

A `FAIL` names the test. `TestGlanceCacheMaintenance_Contract` and `TestGlanceDownloadPrefer_Contract`
read the expected behaviour from the value they are given.

---

## 3. Teardown steps

Stops the server, removes the RGW container and everything under `/tmp/ls678h`: the binary, the
database, the configuration, the stores' local files, the log and the env file. The RGW bucket goes
with its container. The run created nothing else.

```bash
pkill -x ls678-srv; for i in $(seq 1 40); do pgrep -x ls678-srv >/dev/null || break; sleep 0.25; done
pgrep -x ls678-srv >/dev/null && echo "ls678-srv STILL RUNNING" || echo "server stopped"
ENG=$(command -v podman || command -v docker); $ENG rm -f ls678-rgw >/dev/null 2>&1; [ -n "$($ENG ps -aq --filter 'name=^ls678-rgw$' 2>/dev/null)" ] && echo "ls678-rgw STILL THERE" || echo "container removed"
rm -rf /tmp/ls678h
[ -e /tmp/ls678h ] && echo "/tmp/ls678h STILL THERE" || echo "TEARDOWN OK"
```

**Pass =** `server stopped`, `container removed`, `TEARDOWN OK`. Safe to run twice.

---

## Troubleshooting

- **`RGW NOT READY`:** the last log lines show where the demo stopped. A hang at `Creating bucket...`
  means the container's hostname is not `rgw`. A pull error needs access to `quay.io`.
- **`SERVER DID NOT START`:** read `/tmp/ls678h/server.log`. `Failed to bind` means a port was taken
  after §1.1's check.
- **The `s3` store missing, or `file?prefer=s3` not returning the original:** `server.log` names an S3
  client error; check that `ls678-rgw` runs and answers on `127.0.0.1:48080`.
- **`openstack` reaches another cloud or fails to authenticate:** `osc` runs the client with an empty
  environment plus this server's `OS_*`. Run `. /tmp/ls678h/env; osc token issue` to check.
- **`openstack image create` without `--file` creates an `active` empty image** in a non-interactive
  shell (it uploads the empty stdin). The blocks create images through the API (`mkimg`) instead.

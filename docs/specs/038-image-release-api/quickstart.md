# Quickstart: verify Image per release

Stub mode covers everything but the real `web-download` fetch and `prefer` across two stores. Run
from the root of the `feature/678` worktree.

## 1. Unit tests, both backends

```bash
make db-up
LIGHTSTACK_TEST_DB_URL='postgres://lightstack:secret@localhost:5432/lightstack?sslmode=disable' go test -p 1 ./internal/... ./pkg/storage/...
LIGHTSTACK_TEST_DB_URL='sqlite:///tmp/ls-test/t.db' go test -p 1 ./internal/... ./pkg/storage/...
go test -p 1 ./internal/glance/ -run 'Version|Route|Cache|Store|Prefer|Disconnect|WebDownload|ImportFrom' -v
```

Expected: green. Each per-release test runs against both entries.

## 2. Start Lightstack, once per value

```bash
make build
cp config/lightstack.yaml /tmp/ls.yaml
LIGHTSTACK_API_VERSION=actual ./bin/lightstack --config /tmp/ls.yaml &   # later: previous
source ~/.lightstack-env
T=$(openstack token issue -f value -c id)
G=http://localhost:9292
h() { curl -s -o /dev/null -w '%{http_code} %header{allow}\n' -H "X-Auth-Token: $T" "$@"; }
```

## 3. Versions

```bash
curl -s $G/ | jq -c '[.versions[] | [.id, .status]]'
curl -s $G/v2 | jq -c '.version | [.id, .status]'
```

Expected: `previous` — 18 pairs, `["v2.17","CURRENT"]` tenth; `actual` — 19 pairs,
`["v2.18","CURRENT"]` first. `/v2` names the CURRENT one.

## 4. Moved paths and old ones (both values)

```bash
C=$(openstack image create cached --disk-format raw --container-format bare --file /etc/hostname -f value -c id)
openstack cached image queue $C
openstack cached image list
openstack cached image delete $C
openstack cached image queue $C
openstack cached image clear
openstack cached image list
curl -s -H "X-Auth-Token: $T" $G/v2/info/import | jq -c .
curl -s -H "X-Auth-Token: $T" $G/v2/info/stores | jq -c .
h $G/v2/cache/images
h -X POST $G/v2/images/00000000-0000-0000-0000-000000000000/stage
h $G/v2/images/00000000-0000-0000-0000-000000000000/import
h $G/v2/stores
```

Expected: every cache command succeeds (today each fails), the first list shows `$C` with its times,
the last list is empty; `import-methods` and `stores` documents; `405 PUT, DELETE`, `405 PUT`,
`405 POST`, `404`.

## 5. Cache maintenance

```bash
h -X POST $G/v2/cache/clean
curl -s -X POST -H "X-Auth-Token: $T" $G/v2/cache/prune
h $G/v2/cache/nodes/00000000-0000-0000-0000-000000000000
```

Expected under `actual` as admin: `200`, `{"total_files_pruned":0,"total_bytes_pruned":0}`, `409`.
Under `previous`: `405 PUT, DELETE` twice, then `404`. As a member (`demo` user): `403` for all three
under `actual`.

## 6. `web-download` (both values)

```bash
ID=$(openstack image create wd --disk-format raw --container-format bare -f value -c id)
curl -s -o /dev/null -w '%{http_code}\n' -X POST -H "X-Auth-Token: $T" -H 'Content-Type: application/json' \
  $G/v2/images/$ID/import -d '{"method":{"name":"web-download","uri":"http://2130706433/x"}}'
curl -s -o /dev/null -w '%{http_code}\n' -X POST -H "X-Auth-Token: $T" -H 'Content-Type: application/json' \
  $G/v2/images/$ID/import -d '{"method":{"name":"web-download","uri":"http://127.0.0.1/x"}}'
curl -s -o /dev/null -w '%{http_code}\n' -X POST -H "X-Auth-Token: $T" -H 'Content-Type: application/json' \
  $G/v2/images/$ID/import -d '{"method":{"name":"web-download","uri":"http://0.0.0.0/x"}}'
```

Expected: `400`, `400`, `400`; the image stays `queued`.

Success path, on a host whose Lightstack reaches the internet:

```bash
curl -s -o /dev/null -w '%{http_code}\n' -X POST -H "X-Auth-Token: $T" -H 'Content-Type: application/json' \
  $G/v2/images/$ID/import -d '{"method":{"name":"web-download","uri":"https://download.cirros-cloud.net/0.6.2/cirros-0.6.2-x86_64-disk.img"}}'
openstack image show $ID -c status -c size -c checksum
```

Expected: `202` once the fetch has ended (about 3 s); `active`. In `local` mode the stored bytes are
normalized to raw, as for an upload, so size and checksum are the raw file's (117440512 bytes for
cirros 0.6.2), not the qcow2's; in `s3` mode they are the file's own. Create the image with the API
or `--file`: `openstack image create` without `--file` uploads an empty stdin in a non-interactive
shell.

## 7. `prefer` (real mode, `glance.storage_mode: local,s3`)

```bash
curl -s -o /tmp/a -H "X-Auth-Token: $T" "$G/v2/images/$ID/file?prefer=s3"
curl -s -o /dev/null -w '%{http_code}\n' -H "X-Auth-Token: $T" "$G/v2/images/$ID/file?prefer=swift"
```

Expected under `actual`: the image's bytes (`md5sum /tmp/a` matches), read from S3 (the log names the
store); `400`. Under `previous`: the same bytes, then `200`.

## 8. Contract suite, once per value

```bash
LIGHTSTACK_API_VERSION=actual   go test ./test/contract/glance/... ./test/contract/ -run 'Glance|VersionTable'
LIGHTSTACK_API_VERSION=previous go test ./test/contract/glance/... ./test/contract/ -run 'Glance|VersionTable'
./test/quick_test.sh
```

## 9. A process that stops mid-upload (both values)

```bash
U=$(openstack image create halfway --disk-format raw --container-format bare -f value -c id)
head -c 200000000 /dev/zero | curl -s -X PUT -H "X-Auth-Token: $T" -H 'Content-Type: application/octet-stream' --limit-rate 1M -T - $G/v2/images/$U/file &
sleep 3
pkill -9 -x lightstack
openstack image show $U -c status
LIGHTSTACK_API_VERSION=actual ./bin/lightstack --config /tmp/ls.yaml &
sleep 5
openstack image show $U -c status
sleep 65
openstack image show $U -c status
curl -s -o /dev/null -w '%{http_code}\n' -X PUT -H "X-Auth-Token: $T" -H 'Content-Type: application/octet-stream' --data-binary @/etc/hostname $G/v2/images/$U/file
openstack image delete $U
```

Expected: the first `show` fails (the server is gone). Right after the restart the image is still
`saving`: the stopped process's heartbeat is younger than the 60 s stale window, so the startup pass
leaves it. After the window the periodic pass sets it `killed`; a new upload to it answers `409`; the
delete succeeds and removes its partial data (in local mode, no `image-$U.raw*` file is left under
the images directory).

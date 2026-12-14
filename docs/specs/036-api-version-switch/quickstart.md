# Quickstart: verify `api_version`

Stub mode is enough for every check. From the repository root of the `feature/673` worktree.

## 1. Unit tests, both backends

```bash
make db-up
LIGHTSTACK_TEST_DB_URL='postgres://lightstack:secret@localhost:5432/lightstack?sslmode=disable' go test -p 1 ./...
LIGHTSTACK_TEST_DB_URL='sqlite:///tmp/ls-test/t.db' go test -p 1 ./...
go test ./internal/apiversion/ ./internal/common/ ./cmd/lightstack/ -run 'APIVersion|Select|Release|StartupRefusal' -v
```

Expected: green. The version-document tests run each document for `actual` and `previous`.

## 2. The setting at startup

```bash
make build
cp config/lightstack.yaml /tmp/ls.yaml
./bin/lightstack --config /tmp/ls.yaml 2>&1 | grep -m1 'API version'
LIGHTSTACK_API_VERSION=previous ./bin/lightstack --config /tmp/ls.yaml 2>&1 | grep -m1 'API version'
LIGHTSTACK_API_VERSION=bogus ./bin/lightstack --config /tmp/ls.yaml; echo "exit=$?"
```

Expected: `API version: actual (OpenStack 2026.2 Hibiscus)`; `API version: previous (OpenStack 2026.1
Gazpacho)`; the third exits non-zero with `api_version "bogus" is not valid; accepted values: actual,
previous`. Stop the first two with Ctrl-C.

## 3. Documents unchanged

With Lightstack running (`make run`), for each value:

```bash
for u in :35357/ :35357/v3 :8774/ :8774/v2.1 :9696/ :9696/v2.0 :8776/ :8776/v3 :9292/ :9292/v2 :8778/ :8778/v1; do
  curl -s "http://localhost$u" | jq -c .
done
curl -sI http://localhost:8774/v2.1 | grep -i '^openstack-api'
```

Expected: identical to `main`'s output, except `:8776/` now shows `"version":"3.71"`. The Network
extension list needs a token: `openstack extension list --network -c Alias -f value`.

## 4. Same database, both values

Start with `actual`, create a network and a volume, stop; start with `LIGHTSTACK_API_VERSION=previous`;
the log shows `Database is already up to date`, and `openstack network list` / `openstack volume list`
show both resources. Back to `actual`: the same.

## 5. Chart

```bash
helm unittest charts/lightstack
helm template t charts/lightstack --set apiVersion=previous | grep -A1 'LIGHTSTACK_API_VERSION'
helm template t charts/lightstack --set apiVersion=bogus; echo "exit=$?"
helm template t charts/lightstack --set 'extraEnv[0].name=LIGHTSTACK_API_VERSION' --set 'extraEnv[0].value=previous'; echo "exit=$?"
```

Expected: unit tests green; `value: "previous"` under `LIGHTSTACK_API_VERSION`; the last two fail (schema; reserved variable).

## 6. Contract tests per value

```bash
docker compose -f deployments/docker-compose.yml up -d
(cd test/contract && go test ./... -count=1)
docker compose -f deployments/docker-compose.yml down
LIGHTSTACK_API_VERSION=previous docker compose -f deployments/docker-compose.yml up -d
(cd test/contract && LIGHTSTACK_API_VERSION=previous go test ./... -count=1)
./test/quick_test.sh
```

Expected: green for both.

# Quickstart: verify Identity per release

Stub mode is enough. Run from the root of the `feature/674` worktree.

## 1. Unit tests, both backends

```bash
make db-up
LIGHTSTACK_TEST_DB_URL='postgres://lightstack:secret@localhost:5432/lightstack?sslmode=disable' go test -p 1 ./internal/...
LIGHTSTACK_TEST_DB_URL='sqlite:///tmp/ls-test/t.db' go test -p 1 ./internal/...
go test -p 1 ./internal/keystone/ -run 'Audit|Revocation|Revoke|UserTokens|CredentialUpdate|S3Tokens' -v
```

Expected: green. Each per-release test runs against both entries.

## 2. Start Lightstack, once per value

```bash
make build
cp config/lightstack.yaml /tmp/ls.yaml
LIGHTSTACK_API_VERSION=actual ./bin/lightstack --config /tmp/ls.yaml &   # later: previous
K=http://localhost:35357/v3
auth() { curl -si "$K/auth/tokens" -H 'Content-Type: application/json' -d "$1" | awk 'tolower($1)=="x-subject-token:"{print $2}' | tr -d '\r'; }
A=$(auth '{"auth":{"identity":{"methods":["password"],"password":{"user":{"name":"admin","domain":{"id":"default"},"password":"secret"}}}}}')
B=$(auth '{"auth":{"identity":{"methods":["token"],"token":{"id":"'"$A"'"}},"scope":{"project":{"name":"default","domain":{"id":"default"}}}}}')
C=$(auth '{"auth":{"identity":{"methods":["token"],"token":{"id":"'"$B"'"}},"scope":{"project":{"name":"default","domain":{"id":"default"}}}}}')
v() { curl -s -o /dev/null -w '%{http_code} ' "$K/auth/tokens" -H "X-Auth-Token: $1" -H "X-Subject-Token: $1"; }
```

## 3. The audit chain (both values)

```bash
for t in "$A" "$B" "$C"; do curl -s "$K/auth/tokens" -H "X-Auth-Token: $A" -H "X-Subject-Token: $t" | jq -c .token.audit_ids; done
```

Expected: `[a]`, then `[b, a]`, then `[c, a]`: every derived token's second entry is A's id.

## 4. Cascade

```bash
curl -s -o /dev/null -w '%{http_code}\n' -X DELETE "$K/auth/tokens" -H "X-Auth-Token: $A" -H "X-Subject-Token: $A"
v "$A"; v "$B"; v "$C"; echo
```

Expected:
- `actual`: `204`, then `401 401 401`;
- `previous`: `204`, then `401 200 200`.

Re-issue the chain and repeat with `"$K/auth/tokens?cascade=false"`. Under `actual` the result is
then `401 200 200`.

## 5. A user ends all sessions

Re-issue A and B as in step 2 first.

```bash
U=$(curl -s "$K/auth/tokens" -H "X-Auth-Token: $A" -H "X-Subject-Token: $A" | jq -r .token.user.id)
curl -s -o /dev/null -w '%{http_code}\n' -X DELETE "$K/users/$U/tokens" -H "X-Auth-Token: $A"
v "$A"; v "$B"
```

Expected:
- `actual`: `204`, then both tokens are refused;
- `previous`: `404`, and both tokens are still valid.

## 6. Credential update

```bash
T=$(auth '{"auth":{"identity":{"methods":["password"],"password":{"user":{"name":"admin","domain":{"id":"default"},"password":"secret"}}},"scope":{"project":{"name":"default","domain":{"id":"default"}}}}}')
ID=$(curl -s "$K/credentials" -H "X-Auth-Token: $T" -H 'Content-Type: application/json' \
  -d '{"credential":{"type":"cert","user_id":"'"$U"'","blob":"one"}}' | jq -r .credential.id)
curl -s -X PATCH "$K/credentials/$ID" -H "X-Auth-Token: $T" -H 'Content-Type: application/json' \
  -d '{"credential":{"blob":"two","project_id":"x"}}' | jq -c .
curl -s "$K/credentials/$ID" -H "X-Auth-Token: $T" | jq -r .credential.blob
```

Expected, both values: `400` naming `project_id`, and the blob still reads `one`.

With the OpenStack CLI (python-openstackclient 10.4.0, `OS_*` set for `admin`):

```bash
openstack credential set --user admin --type cert --data three "$ID"; echo "rc=$?"
openstack credential show "$ID" -f value -c blob
```

Expected, both values: the command fails with `400` "Invalid input for field 'credential': Additional
properties are not allowed ('type' was unexpected)", as against upstream Gazpacho and Hibiscus, and
the blob still reads `one` (verified 2026-12-16, T043).

## 7. Contract tests

```bash
LIGHTSTACK_API_VERSION=actual   go test ./test/contract/keystone/ -v   # against a server started with actual
LIGHTSTACK_API_VERSION=previous go test ./test/contract/keystone/ -v   # against a server started with previous
```

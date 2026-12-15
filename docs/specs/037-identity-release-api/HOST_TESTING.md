# Host testing guide — SPEC-037 Identity API per OpenStack release (stub mode, one host)

Validates cloud-storage#674 on one host: the `api_version` switch changes what the Identity API does,
on the same database, in both directions. Under `actual` (2026.2 Hibiscus), revoking a token revokes the
tokens derived from it, and `DELETE /v3/users/{id}/tokens` ends all of a user's sessions. Under `previous`
(2026.1 Gazpacho), neither happens. Both values carry the audit chain and take only `blob` on a credential
update (SC-001–SC-005).

Run all commands from the repo root, top to bottom: §0, §1, §2, §3. Shell **T1** runs everything; the
server runs detached, and a helper restarts it with the other value.

The run builds the branch into `/tmp/ls674h/ls674-srv` and starts it in stub mode on its own SQLite
database, `/tmp/ls674h/ls.db`:
- **Ports:** Lightstack's defaults (Keystone `35357`, Nova `8774`, Neutron `9696`, Cinder `8776`,
  Glance `9292`, metadata `8775`). The OpenStack client and the contract tests follow the service catalog,
  which names these ports, so §1 refuses to start while any of them is taken.
- **The switch:** `lsstart <value>` stops the server and starts it again with
  `LIGHTSTACK_API_VERSION=<value>` on the same database, as an operator switching a deployment would.
- **Fixture:** a second user, `ls674-alice`, with the `member` role in `default`.

To start over, run §3 first.

| Validates                                                                                                                                              | Proved in |
|--------------------------------------------------------------------------------------------------------------------------------------------------------|-----------|
| US1, FR-001–FR-003: the audit chain in every token body, the Identity version document under `actual`                                                  | 2.1       |
| US1, FR-004–FR-006, SC-001: cascade, `?cascade=false`, middle of a chain, under `actual`                                                               | 2.2       |
| US3, FR-007–FR-009, SC-003: a user, or an administrator, ends all of the user's sessions under `actual`; 403, 405 and 401                              | 2.3       |
| US2, FR-010, FR-011, SC-004: credential PATCH takes `blob` only, upstream's messages, nothing written on a refusal; `openstack credential set` refused | 2.4       |
| The switch `actual` → `previous`: same version, tokens and revocations survive                                                                         | 2.5       |
| US1, US3 under `previous`: no cascade, `?cascade` ignored, the user-tokens path absent                                                                 | 2.6       |
| US2 under `previous`: the same credential refusals                                                                                                     | 2.7       |
| The switch `previous` → `actual`: a chain issued under `previous` is cascaded under `actual`                                                           | 2.8       |
| SC-005: the Identity contract tests under each value                                                                                                   | 2.9       |

Not host-tested here, each covered by the unit tests named:
- **Both database backends.** The run uses SQLite; every unit test runs on PostgreSQL and SQLite.
- **Two nodes on one database (FR-006).** `TestRevokeCascadeSeenByAnotherNode`. A second node needs
  PostgreSQL; SQLite serves one node.
- **A token without an audit chain is refused (FR-003).** `TestTokenWithoutAuditChainRefused`. The
  runbook cannot sign one without the JWT secret.
- **Revocation instants, clock skew, pruning and a store that fails.** `TestRevoke*`, `TestRevocation*`.
- **`audit_ids` in the `/v3/s3tokens` and `/v3/ec2tokens` bodies.** `TestS3TokensBodyCarriesFreshAuditID`.
- **Every credential refusal and its message.** `TestUpdateCredentialRefusesAllButBlob`,
  `TestUpdateCredentialUnreadableBody`, `TestPyString`.
- **Real mode.** Identity behaves the same in real mode; stub mode is enough.

---

## 0. Prerequisites

One block; it needs no root and no container engine. It needs:
- `go`, the version `go.mod` names: builds the branch and runs the contract tests (2.9).
- `curl`, `jq`: the client side.
- `openstack` (python-openstackclient; verified with 7.0.0 and 10.4.0): the client check in 2.4 and 2.7.
- `ss`, `sed`, `grep`, `awk`, `pgrep`, `pkill`: setup, the switch and teardown.

```bash
missing=0
for t in go curl jq openstack ss sed grep awk pgrep pkill; do command -v $t >/dev/null || { echo "MISSING: $t"; missing=1; }; done
command -v go >/dev/null && echo "go: $(go env GOVERSION), go.mod wants $(awk '/^go /{print $2}' go.mod)"
command -v jq >/dev/null && jq --version
command -v curl >/dev/null && curl --version | head -1
command -v openstack >/dev/null && openstack --version
[ "$missing" = 0 ] && echo "PREREQS OK" || echo "PREREQS FAILED: install the missing tools above, then re-run"
```

**Pass =** `PREREQS OK`, no `MISSING:` line, and `go` at least the version `go.mod` wants.

Install anything reported missing yourself before going on; this runbook installs nothing.

---

## 1. Setup steps

**Shell T1** — keep it for the whole run.

The block first refuses to run:
- while port `35357`, `8774`, `9696`, `8776`, `9292` or `8775` is taken;
- while an `ls674-srv` from an earlier run is still running.

Then it:
1. builds the branch into `/tmp/ls674h/ls674-srv`. The short name matters: `pkill -x` matches at most 15
   characters of a process name;
2. writes `/tmp/ls674h/ls.yaml`, the branch's `config/lightstack.yaml` with the database on
   `sqlite:///tmp/ls674h/ls.db`, the state root on `/tmp/ls674h/state` and Cinder and Glance in stub
   mode;
3. writes `/tmp/ls674h/env`, which every later block sources. It holds `K` (Keystone's `/v3`), the seeded
   ids and the helpers below;
4. starts the server under `actual`;
5. creates `ls674-alice` with the `member` role in `default`.

| Helper                               | Does                                                                                                           |
|--------------------------------------|----------------------------------------------------------------------------------------------------------------|
| `lsstart <value>` / `lsstop`         | (re)start the server with `LIGHTSTACK_API_VERSION=<value>` / stop it; prints the `API version:` line it logged |
| `pw <user> <password>`               | issue an unscoped password token                                                                               |
| `admin`                              | issue `admin`'s token scoped to `default`                                                                      |
| `from <token>`                       | issue a token from `<token>` with the `token` method, scoped to `default`                                      |
| `v <token>…`                         | validate each token as itself; prints one status per token                                                     |
| `aud <token>`                        | the token's `audit_ids`, as `GET /v3/auth/tokens` renders them                                                 |
| `rev <token> [query]`                | `DELETE /v3/auth/tokens[query]` with the token as caller and subject                                           |
| `ut <method> <user id> [token]`      | `<method> /v3/users/<id>/tokens`                                                                               |
| `cpatch <token> <credential> <body>` | `PATCH /v3/credentials/<id>`; prints the status and the message, or the new blob                               |
| `blob <token> <credential>`          | the credential's stored blob                                                                                   |
| `osc …`                              | `openstack` against this server as `admin`, ignoring any `OS_*` or `clouds.yaml` of yours                      |

```bash
if ss -lnt | grep -qE ':(35357|8774|9696|8776|9292|8775) '; then
  echo "STOP: port 35357, 8774, 9696, 8776, 9292 or 8775 is taken (ss -lnt shows which); stop that service, then re-run this block"
elif pgrep -x ls674-srv >/dev/null; then
  echo "STOP: ls674-srv from an earlier run is still running; run §3, then re-run this block"
else
  rm -rf /tmp/ls674h; mkdir -p /tmp/ls674h/state
  go build -o /tmp/ls674h/ls674-srv ./cmd/lightstack && echo "BUILT /tmp/ls674h/ls674-srv"
  sed -e 's|^. state_path: .*|state_path: /tmp/ls674h/state|' -e 's|^  url: "postgres://.*|  url: "sqlite:///tmp/ls674h/ls.db"|' -e 's|^  storage_mode: local |  storage_mode: stub |' config/lightstack.yaml > /tmp/ls674h/ls.yaml
  grep -cE '^state_path: /tmp/ls674h/state|sqlite:///tmp/ls674h/ls.db|^  storage_mode: stub ' /tmp/ls674h/ls.yaml
  cat > /tmp/ls674h/env <<'EOF'
export K=http://localhost:35357/v3
D=/tmp/ls674h
ADMIN_ID=00000000-0000-0000-0000-000000000001
PROJECT_ID=00000000-0000-0000-0000-000000000002
lsstop() { pkill -x ls674-srv; for i in $(seq 1 40); do pgrep -x ls674-srv >/dev/null || return 0; sleep 0.25; done; echo "ls674-srv DID NOT STOP"; }
lsstart() { lsstop; (LIGHTSTACK_API_VERSION=$1 nohup $D/ls674-srv --config $D/ls.yaml >> $D/server.log 2>&1 &); for i in $(seq 1 60); do curl -s -o /dev/null -w '%{http_code}' $K 2>/dev/null | grep -q 200 && break; sleep 0.5; done; if pgrep -x ls674-srv >/dev/null; then grep -o 'API version: .*' $D/server.log | tail -1; else echo "SERVER DID NOT START, see $D/server.log"; tail -5 $D/server.log; fi; }
tok() { curl -si $K/auth/tokens -H 'Content-Type: application/json' -d "$1" | awk 'tolower($1)=="x-subject-token:"{print $2}' | tr -d '\r'; }
pw() { tok '{"auth":{"identity":{"methods":["password"],"password":{"user":{"name":"'"$1"'","domain":{"id":"default"},"password":"'"$2"'"}}}}}'; }
admin() { tok '{"auth":{"identity":{"methods":["password"],"password":{"user":{"name":"admin","domain":{"id":"default"},"password":"secret"}}},"scope":{"project":{"name":"default","domain":{"id":"default"}}}}}'; }
from() { tok '{"auth":{"identity":{"methods":["token"],"token":{"id":"'"$1"'"}},"scope":{"project":{"name":"default","domain":{"id":"default"}}}}}'; }
v() { for t in "$@"; do curl -s -o /dev/null -w '%{http_code} ' $K/auth/tokens -H "X-Auth-Token: $t" -H "X-Subject-Token: $t"; done; echo; }
aud() { curl -s $K/auth/tokens -H "X-Auth-Token: $1" -H "X-Subject-Token: $1" | jq -c .token.audit_ids; }
rev() { curl -s -o /dev/null -w 'revoke %{http_code}\n' -X DELETE "$K/auth/tokens$2" -H "X-Auth-Token: $1" -H "X-Subject-Token: $1"; }
ut() { if [ -n "$3" ]; then curl -s -o /dev/null -w '%{http_code}\n' -X $1 $K/users/$2/tokens -H "X-Auth-Token: $3"; else curl -s -o /dev/null -w '%{http_code}\n' -X $1 $K/users/$2/tokens; fi; }
cpatch() { curl -s -o $D/body -w '%{http_code} ' -X PATCH $K/credentials/$2 -H "X-Auth-Token: $1" -H 'Content-Type: application/json' -d "$3"; jq -r '.error.message // .credential.blob' $D/body; }
blob() { curl -s $K/credentials/$2 -H "X-Auth-Token: $1" | jq -r .credential.blob; }
osc() { env -i PATH=$PATH HOME=$HOME OS_AUTH_URL=$K OS_IDENTITY_API_VERSION=3 OS_USERNAME=admin OS_PASSWORD=secret OS_PROJECT_NAME=default OS_USER_DOMAIN_NAME=Default OS_PROJECT_DOMAIN_NAME=Default openstack "$@"; }
EOF
  . /tmp/ls674h/env
  lsstart actual
  T=$(admin)
  DOM=$(curl -s $K/users/$ADMIN_ID -H "X-Auth-Token: $T" | jq -r .user.domain_id)
  ALICE_ID=$(curl -s $K/users -H "X-Auth-Token: $T" -H 'Content-Type: application/json' -d '{"user":{"name":"ls674-alice","password":"Ls674-alice-pw","domain_id":"'"$DOM"'","default_project_id":"'"$PROJECT_ID"'"}}' | jq -r .user.id)
  MEMBER=$(curl -s "$K/roles?name=member" -H "X-Auth-Token: $T" | jq -r '.roles[0].id')
  curl -s -o /dev/null -w 'assign member: %{http_code}\n' -X PUT $K/projects/$PROJECT_ID/users/$ALICE_ID/roles/$MEMBER -H "X-Auth-Token: $T"
  echo "ALICE_ID=$ALICE_ID" >> /tmp/ls674h/env
  echo "alice: $ALICE_ID"
fi
```

**Pass =**
- `BUILT /tmp/ls674h/ls674-srv`, then `4`: the four configuration lines rewritten (state root, database,
  Cinder's and Glance's storage mode);
- `API version: actual (OpenStack 2026.2 Hibiscus)`;
- `assign member: 204`, and `alice:` followed by a UUID.

A `STOP:` line means nothing was done: fix what it names and re-run the block. `SERVER DID NOT START`
prints the end of `/tmp/ls674h/server.log`.

---

## 2. Test steps

All in **T1**. Each block sources `/tmp/ls674h/env` first, so T1 may also be a new shell in the repo
root. 2.1–2.4 run under `actual`, 2.5 switches to `previous`, 2.8 switches back. Run them in order.

### 2.1 The audit chain and the version, under `actual`

`A` is a password token, `B` is issued from `A` and `C` from `B`, both with the `token` method.

```bash
. /tmp/ls674h/env
curl -s $K | jq -c '.version | {id, status}'
A=$(pw admin secret); B=$(from $A); C=$(from $B)
aud $A; aud $B; aud $C
jq -n --argjson a "$(aud $A)" --argjson b "$(aud $B)" --argjson c "$(aud $C)" 'if ($a|length)==1 and ($b|length)==2 and $b[1]==$a[0] and $c[1]==$a[0] and ([$a[0],$b[0],$c[0]]|unique|length)==3 then "CHAIN OK" else "CHAIN WRONG" end'
```

**Expect:**
- `{"id":"v3.14","status":"stable"}`;
- three lines: `["a"]`, then `["b","a"]`, then `["c","a"]`, each id 22 characters, URL-safe base64:
  a derived token names its own id first and the chain's root, `A`'s id, second;
- `"CHAIN OK"`.

### 2.2 Cascade, under `actual`

Three fresh chains, each revoked a different way: `A` with the default, `A` with `?cascade=false`, and `B`,
the middle of the chain.

```bash
. /tmp/ls674h/env
A=$(pw admin secret); B=$(from $A); C=$(from $B); rev $A; v $A $B $C
A=$(pw admin secret); B=$(from $A); C=$(from $B); rev $A '?cascade=false'; v $A $B $C
A=$(pw admin secret); B=$(from $A); C=$(from $B); rev $B; v $A $B $C
```

**Expect** six lines:
1. `revoke 204`, then `401 401 401`: revoking the root revokes the chain;
2. `revoke 204`, then `401 200 200`: `?cascade=false` revokes the one token;
3. `revoke 204`, then `200 401 200`: `C`'s chain is rooted at `A`, not `B`, so revoking `B` revokes `B`
   alone, as upstream.

### 2.3 A user ends all sessions, under `actual`

`X1` and `X2` are alice's tokens, `T` is the admin's.

```bash
. /tmp/ls674h/env
X1=$(pw ls674-alice Ls674-alice-pw); X2=$(pw ls674-alice Ls674-alice-pw); T=$(admin)
echo "alice for admin: $(ut DELETE $ADMIN_ID $X1)"
echo "GET on the path: $(ut GET $ALICE_ID $X1)"
echo "no token: $(ut DELETE $ALICE_ID)"
echo "alice for herself: $(ut DELETE $ALICE_ID $X1)"; v $X1 $X2
X3=$(pw ls674-alice Ls674-alice-pw); v $X3
echo "admin for alice: $(ut DELETE $ALICE_ID $T)"; v $X3 $T
echo "admin for no such user: $(ut DELETE 00000000-0000-0000-0000-0000000000ff $T)"
```

**Expect:**
- `alice for admin: 403`, `GET on the path: 405`, `no token: 401`;
- `alice for herself: 204`, then `401 401`: both tokens are gone, the caller's own included;
- `200`: a login after the call works;
- `admin for alice: 204`, then `401 200`: alice's token is gone, the admin's stays;
- `admin for no such user: 404`.

### 2.4 Credential update, under `actual`

The block creates a `cert` credential with blob `one`, sends four bodies the API must refuse, reads the
blob back, then sends a valid one. Last, it tries `openstack credential set`, which sends `type` with the
blob.

```bash
. /tmp/ls674h/env
T=$(admin)
CRED=$(curl -s $K/credentials -H "X-Auth-Token: $T" -H 'Content-Type: application/json' -d '{"credential":{"type":"cert","user_id":"'"$ADMIN_ID"'","blob":"one"}}' | jq -r .credential.id); echo "CRED=$CRED" >> $D/env
cpatch $T $CRED '{"credential":{"blob":"two","project_id":"x"}}'
cpatch $T $CRED '{"credential":{"user_id":"u","blob":"two","type":"ec2"}}'
cpatch $T $CRED '{"credential":{"blob":1}}'
cpatch $T $CRED '{"credential":{}}'
echo "blob after refusals: $(blob $T $CRED)"
cpatch $T $CRED '{"credential":{"blob":"two"}}'
osc credential set --user admin --type cert --data three $CRED; echo "openstack rc=$?"
echo "blob after openstack: $(blob $T $CRED)"
```

**Expect:**
- `400 Invalid input for field 'credential': Additional properties are not allowed ('project_id' was unexpected)`;
- `400 Invalid input for field 'credential': Additional properties are not allowed ('type', 'user_id' were unexpected)`;
- `400 Invalid input for field 'credential/blob': 1 is not of type 'string'`;
- `400 Invalid input for field 'credential': 'blob' is a required property`;
- `blob after refusals: one`: a refusal writes nothing;
- `200 two`: a body with `blob` alone is taken;
- the client fails with `BadRequestException: 400: Client Error for url: …, Invalid input for field
  'credential': Additional properties are not allowed ('type' was unexpected)`, then `openstack rc=1` and
  `blob after openstack: two`. Upstream refuses this command the same way under both releases.

### 2.5 Switch to `previous`

Still under `actual`, the block issues a chain `S` → `S2` and revokes a fresh token `R`. Then it restarts the
server under `previous` on the same database and checks what carried over.

```bash
. /tmp/ls674h/env
S=$(pw admin secret); S2=$(from $S); R=$(pw admin secret); rev $R
lsstart previous
curl -s $K | jq -c '.version | {id, status}'
v $S $S2 $R
aud $S2
```

**Expect:**
- `revoke 204`;
- `API version: previous (OpenStack 2026.1 Gazpacho)`;
- `{"id":"v3.14","status":"stable"}`: both releases ship Identity `v3.14`;
- `200 200 401`: tokens issued under `actual` stay valid, and a revocation made under `actual` stays
  in force;
- `["s2","s"]`: two ids, the chain still rendered under `previous`.

### 2.6 No cascade and no user-tokens path, under `previous`

```bash
. /tmp/ls674h/env
A=$(pw admin secret); B=$(from $A); C=$(from $B); rev $A; v $A $B $C
A=$(pw admin secret); B=$(from $A); C=$(from $B); rev $A '?cascade=true'; v $A $B $C
X1=$(pw ls674-alice Ls674-alice-pw); T=$(admin)
echo "alice for herself: $(ut DELETE $ALICE_ID $X1)"; echo "admin for alice: $(ut DELETE $ALICE_ID $T)"; v $X1
```

**Expect:**
- `revoke 204`, then `401 200 200`, twice: under `previous` revoking a token revokes that token only,
  and `?cascade=true` is ignored, as in Gazpacho;
- `alice for herself: 404`, `admin for alice: 404`: the path does not exist in Gazpacho;
- `200`: alice's token is still valid.

### 2.7 Credential update, under `previous`

The credential from 2.4, blob `two`.

```bash
. /tmp/ls674h/env
T=$(admin)
cpatch $T $CRED '{"credential":{"blob":"three","project_id":"x"}}'
cpatch $T $CRED '{"credential":"x"}'
echo "blob after refusals: $(blob $T $CRED)"
osc credential set --user admin --type cert --data three $CRED; echo "openstack rc=$?"
cpatch $T $CRED '{"credential":{"blob":"three"}}'
```

**Expect:**
- `400 Invalid input for field 'credential': Additional properties are not allowed ('project_id' was unexpected)`;
- `400 Invalid input for field 'credential': "x" is not of type 'object'`;
- `blob after refusals: two`;
- the client fails with the same `BadRequestException: 400` naming `'type'` as in 2.4, then `openstack rc=1`;
- `200 three`: the update takes `blob` only under both values.

### 2.8 Switch back to `actual`

Still under `previous`, the block issues a chain. Then it restarts under `actual` and revokes the chain's root.

```bash
. /tmp/ls674h/env
A=$(pw admin secret); B=$(from $A); C=$(from $B)
lsstart actual
v $A $B $C
rev $A; v $A $B $C
X1=$(pw ls674-alice Ls674-alice-pw); echo "alice for herself: $(ut DELETE $ALICE_ID $X1)"; v $X1
```

**Expect:**
- `API version: actual (OpenStack 2026.2 Hibiscus)`;
- `200 200 200`;
- `revoke 204`, then `401 401 401`: a chain issued under `previous` is recorded the same way, so the
  cascade covers it;
- `alice for herself: 204`, then `401`: the path is back.

### 2.9 The Identity contract tests, under each value

The block runs the Keystone contract package and the version-table contract test against a server under
`actual`, then under `previous`. `LIGHTSTACK_API_VERSION` tells the tests which value the server runs.
Under half a minute per value.

```bash
. /tmp/ls674h/env
for val in actual previous; do lsstart $val; LIGHTSTACK_API_VERSION=$val go test -count=1 ./test/contract/keystone/ 2>&1 | tail -3; LIGHTSTACK_API_VERSION=$val go test -count=1 ./test/contract/ -run TestVersionDocumentsServeTheSelectedRelease 2>&1 | tail -1; done
```

**Expect,** for each value:
- its `API version:` line;
- `ok  	github.com/cobaltcore-dev/lightstack/test/contract/keystone`, then
  `ok  	github.com/cobaltcore-dev/lightstack/test/contract`.

A `FAIL` names the test. `TestKeystoneTokenRevocationCascade_Contract` and
`TestKeystoneRevokeUserTokens_Contract` are this feature's; each reads the expected behaviour from the
value it is given.

---

## 3. Teardown steps

Stops the server and removes everything under `/tmp/ls674h`: the binary, the database, the
configuration, the log and the env file. The run created nothing else. The contract tests clean up their
own users, and the database goes with the directory.

```bash
pkill -x ls674-srv; for i in $(seq 1 40); do pgrep -x ls674-srv >/dev/null || break; sleep 0.25; done
pgrep -x ls674-srv >/dev/null && echo "ls674-srv STILL RUNNING" || echo "server stopped"
rm -rf /tmp/ls674h
[ -e /tmp/ls674h ] && echo "/tmp/ls674h STILL THERE" || echo "TEARDOWN OK"
```

**Pass =** `server stopped`, `TEARDOWN OK`. Safe to run twice.

---

## Troubleshooting

- **`SERVER DID NOT START`:** read `/tmp/ls674h/server.log`. `Failed to bind` means a port was taken after
  §1's check.
- **Every token `401`:** an earlier Lightstack is answering on `35357`. `pgrep -a lightstack` shows it;
  stop it, run §3, then §1.
- **`openstack` reaches another cloud or fails to authenticate:** `osc` runs the client with an
  empty environment plus this server's `OS_*`, so neither your `OS_*` nor `OS_CLOUD` applies. Run
  `. /tmp/ls674h/env; osc token issue` to check that it reaches this server.

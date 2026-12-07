# OpenStack CLI Conformance Suite (SPEC-031)

Systematic verification that the **built lightstack binary** works against the
**python OpenStack CLI** (`openstack`) across all cases — every CLI-exposed
operation of the five services, happy path and negative path — enforced in CI.

Implements [SPEC-031](../../docs/specs/031-cli-conformance-test-environment/plan.md)
for [issue #105](https://github.com/cobaltcore-dev/lightstack/issues/105).

## Quick start

```bash
make test-cli                   # rebuilds and tests this checkout's binary in Docker
# or, against an already-running server (stub mode, default creds):
./test/cli/bin/run.sh
./test/cli/bin/coverage.sh      # the coverage gate — see below
```

Requirements: `bash`, `jq`, `curl`, `python3`, `md5sum` (coreutils — the
image suite checksums its uploads; macOS ships `md5` instead), and the pinned
CLI (`pip install -c test/cli/constraints.txt python-openstackclient`, or
point `OPENSTACK_CLI` at an existing binary).

## How it works

```
bin/run.sh ── sources ──> lib/common.sh ──> lib/assert.sh, lib/report.sh
    │                                                │
    │  fixtures_ensure/teardown (lib/fixtures.sh)    │ results.json + results.junit.xml
    ▼                                                ▼
suites/<service>.sh   ── case records ──> results/results.json ──> bin/coverage.sh
manifest/<service>.json ──────────────────────────────────┘ (the gate)
```

- **Suites** (`suites/*.sh`) drive the real `openstack` CLI through the `osc`
  wrapper and record one result per case.
- **Manifests** (`manifest/*.json`) enumerate the command surface per service —
  the machine-checkable definition of "all cases". See
  [manifest/README.md](manifest/README.md) for the schema.
- **The gate** (`bin/coverage.sh`) cross-references manifests with results and
  fails on any tier A/B command that is untested, failing, or skipped.
  `known-failing` cases are allowed only when they are in the checked-in
  [baseline](baseline/known_failures.txt); anything else is a regression and
  fails the gate. No pass-rate thresholds.

## Known-failure baseline

`baseline/known_failures.txt` is the ledger of cases that **cannot pass against
the pinned environment** — currently the stub-mode console (no guest to proxy,
so Nova answers 501) and the OSC 7.0.0 `volume backup show <name>` client bug
(fixed client-side in 7.3.0), plus three application-credential lookup cases where OSC 7.0.0 dereferences a missing resource. Those three cases independently verify the authenticated API 404 before recording the client limitation. One case id per line; blank lines and everything
after `#` are ignored, so every entry carries its reason.

Both gates read the same file:

- `coverage.sh` (the PR gate) fails when any recorded `known-failing` case is
  **not** listed. A listed case that now passes produces a stale-baseline
  warning, not a failure.
- `run.sh --strict` (the nightly) has the same semantics: skip and new
  known-failing fail; baseline entries do not.

When a genuine divergence is fixed, **remove its baseline entry** (and, if the
suite probe self-heals, convert it to a plain assertion). The stale warning will
remind you. A product divergence is not a baseline entry — it is a bug to fix or
a tracked issue.

## Tiers

| Tier | Meaning | Case id | Gated |
|------|---------|---------|-------|
| A | happy path + output shape (`-f json` fields present and typed) | `<manifest id>` | yes |
| B | negative paths (404/400/409 semantics via the CLI) | `<manifest id>.neg` | yes |
| C | cross-service workflows | scenario id, verbatim | nightly (`--strict`) |

Tier B asserts the CLI's refusal and expected error class. The CLI may resolve a
resource before sending a later write, so a case can exercise only that lookup;
see the [manifest guidance](manifest/README.md) for recording the stage covered.

## The lib API (locked)

Suites source `lib/common.sh` and use exactly these:

```bash
osc <args...>        # run the CLI (always -f json unless -f passed; retries
                     # once without -f for formatter-less mutation commands).
                     # Sets OSC_RC, OSC_OUT, OSC_ERR, LAST_CMD, LAST_CMD_MS.

t_begin keystone.project.list      # open a case (id = manifest id)
osc project list
assert_rc 0                        # see lib/assert.sh for all assertions
assert_jq_type '.' array
assert_jq '[.[] | select((.Name // .name) == "default")] | length' 1
t_end                              # close + record the case

t_fail "reason"                    # mark the current case failed (repeatable)
t_known_failure "reason"           # tracked; must also be in the baseline
t_skip "reason"                    # recorded as skipped (fails the gate)
```

## Conventions (mandatory)

1. **Naming**: every resource a case creates is named `cli-conf-<slug>-<unique>`.
   The fixture sweep reclaims anything with the `cli-conf` prefix — floating
   IPs excepted (nameless; suites that allocate them must release them).
2. **Rerun-safety**: a case must pass when run twice against the same server —
   delete a possible leftover before creating, or derive the name from the
   case id.
3. **One manifest file per service**, owned by that service's suite; ids in the
   suite must match ids in the manifest exactly.
4. **Known failures** are recorded in the suite with `t_known_failure`, never
   by deleting the case — and every one needs a reason string *and* a matching
   entry in `baseline/known_failures.txt`. A known-failing case absent from the
   baseline fails both gates; remove the entry when the divergence is fixed.
5. **Output shape matters**: assert the fields the CLI surfaces, not just the
   exit code. Note OSC 7 emits display-cased keys for `list` commands
   (`ID`, `Name`) but raw lowercase API fields for `create`/`show` —
   `(.Name // .name)` covers both.

## Running

```bash
./test/cli/bin/run.sh                     # everything (fixtures + all suites + teardown)
./test/cli/bin/run.sh --suite keystone    # one suite, no teardown (dev iteration)
./test/cli/bin/run.sh --fast              # PR subset (everything except workflows)
./test/cli/bin/run.sh --strict            # nightly: skip + new known-failing fail
./test/cli/bin/run.sh --no-cleanup        # keep fixtures and created resources
bash suites/keystone.sh                   # standalone; results under results/standalone/
./test/cli/bin/coverage.sh                # gate against results/results.json
./test/cli/bin/coverage.sh --strict       # also require tier C (nightly)
python3 -m unittest discover -s test/cli -p 'test_*.py' -v  # harness regression tests; no server needed
```

Environment: the standard `OS_*` variables (defaults match a local stub-mode
deployment: `http://localhost:35357/v3`, `admin`/`secret`), plus `OPENSTACK_CLI`,
`OSC_TIMEOUT` (default 30s), `NO_COLOR`, and `CLI_BASELINE_FILE` (override the
known-failure ledger; used by the harness self-tests).

`make test-cli` always rebuilds `bin/lightstack` and starts the isolated Compose
stack with `--force-compose`; it cannot silently select an older server already
answering on the local ports. Docker is required for this target.

When run directly, if no server is at `OS_AUTH_URL` and docker is available, `run.sh` starts
`deployments/docker-compose.binary-test.yml` — the runtime image with this
checkout's `bin/lightstack` bind-mounted over the in-image binary, so the suite
always exercises the artifact `make build` produced, not a container rebuild.
If a server already answers at `OS_AUTH_URL`, direct `run.sh` uses it as-is. CI
runs the binary natively instead (artifact download + PostgreSQL service).

## Results

- `results/results.json` — aggregate + per-case records (latest full run)
- `results/results.junit.xml` — JUnit XML for CI tooling
- `results/standalone/` — per-run records for standalone suite invocations
- Exit code: 0 iff no case failed (known-failing and skipped do not fail the
  run; the coverage gate and `--strict` evaluate known-failing against the
  baseline)

## Adding a case

1. Add the command to your service's `manifest/<service>.json` (tier A, and
   tier B if a negative case makes sense).
2. Write the case in `suites/<service>.sh` using the id from the manifest
   (`<id>` for tier A, `<id>.neg` for tier B).
3. Run ./test/cli/bin/run.sh --suite <service> while iterating. Since
   coverage.sh checks every manifest, run the full
   ./test/cli/bin/run.sh && ./test/cli/bin/coverage.sh before merging.

## Pinning policy

constraints.txt pins the full resolved CLI dependency set, including
python-openstackclient 7.0.0. Upgrade the set deliberately and review the
expected output changes with it.

# Contract Tests

This directory contains **contract tests** for lightstack's OpenStack API compliance. Contract tests verify that Lightstack implements the OpenStack API specification correctly by using real OpenStack client libraries (gophercloud).

## Purpose

Contract tests ensure **100% API compatibility** with OpenStack:
- Use official OpenStack SDKs (gophercloud for Go)
- Test actual API contracts (request/response format, error codes, behavior)
- Validate against OpenStack specifications, not internal implementation details

## TDD Workflow (Constitution Article III)

**MANDATORY**: All new endpoints MUST follow this test-first workflow:

1. **Write contract test** using gophercloud SDK (see `template_test.go`)
2. **Run test** → Confirm RED (fails)
3. **Get approval** from reviewer on test strategy
4. **Implement endpoint** in `internal/{service}/handlers.go`
5. **Run test** → Confirm GREEN (passes)
6. **Run full suite** → All tests still pass
7. **Record the result** → note the run in the PR; the dated report under `docs/testing/` is a historical snapshot, not a live status document

## Running Contract Tests

### Prerequisites

Lightstack must be running:

```bash
# Start lightstack with Docker Compose
# (path is relative to the repo root)
docker compose -f deployments/docker-compose.yml up -d

# Or run directly
make run
```

Set environment variables:

```bash
# Source the environment file
source ~/.lightstack-env

# Or set manually
export OS_AUTH_URL=http://localhost:35357/v3
export OS_USERNAME=admin
export OS_PASSWORD=secret  # plain dev stack public default (local testing only)
export OS_PROJECT_NAME=default
export OS_USER_DOMAIN_NAME=Default   # the seeded domain name is case-sensitive

# The database of the Lightstack under test, for the few fixtures the API cannot
# create (contract.Seed). Tests that need it skip when it is unset.
export LIGHTSTACK_DB_URL='postgres://lightstack:secret@localhost:5432/lightstack?sslmode=disable'
# or, for a server running on SQLite: sqlite:///var/lib/lightstack/db/lightstack.db
```

### Run All Contract Tests

```bash
# Run all contract tests
go test ./test/contract/... -v

# Or use the runner script (preflight + auth check + per-service pass/fail summary)
./test/run_contract_tests.sh

# Run specific service tests
go test ./test/contract/keystone/... -v
go test ./test/contract/nova/... -v
go test ./test/contract/neutron/... -v
go test ./test/contract/cinder/... -v
go test ./test/contract/glance/... -v

# Run specific endpoint test
go test ./test/contract/keystone -run TestKeystoneCreateUser_Contract -v
```

### CI Integration

Contract tests run in the `contract-tests` job of the main CI pipeline
(`.github/workflows/ci.yml`), as a **soft gate**: `continue-on-error` on the test step, and
the follow-up step requires only an **85% pass rate**, not 100%, so a handful of
known-failing edge cases does not block a PR. The live, per-command gate is the separate
OpenStack CLI conformance suite (`cli-conformance` job, `test/cli/`, `make cli-coverage`),
not this package.

```yaml
# .github/workflows/ci.yml — contract-tests job
- name: Run contract tests
  run: |
    cd test/contract && go test -v ./... -count=1 -timeout=10m
  env:
    OS_AUTH_URL: "http://localhost:35357/v3"
    OS_USERNAME: "admin"
    OS_PASSWORD: "secret"
    OS_PROJECT_NAME: "default"
    OS_USER_DOMAIN_NAME: "Default"
    OS_PROJECT_DOMAIN_NAME: "Default"
```

The job brings up `deployments/docker-compose.yml`, waits for all five
service ports, then runs the suite. Note: the job is currently a soft gate
(`continue-on-error` with a pass-rate floor) — see `ci.yml` for the current
threshold logic.

## Writing Contract Tests

### Use the Template

Copy `template_test.go` and replace placeholders:

```go
package contract_test

import (
    "testing"
    "github.com/gophercloud/gophercloud/openstack/identity/v3/users"
    "github.com/stretchr/testify/assert"
    "github.com/stretchr/testify/require"
)

func TestKeystoneCreateUser_Contract(t *testing.T) {
    SkipIfLightstackNotRunning(t)

    client := SetupIdentityV3Client(t)

    // Test: Create user using gophercloud SDK
    user, err := users.Create(client, users.CreateOpts{
        Name:     "test-user-123",
        Password: "secret123",
    }).Extract()

    // Assertions: Verify OpenStack API contract
    require.NoError(t, err)
    assert.NotEmpty(t, user.ID)
    assert.Equal(t, "test-user-123", user.Name)

    // Cleanup
    defer users.Delete(client, user.ID)
}
```

### Key Principles

1. **Use gophercloud SDK** - Never use raw HTTP calls. Use `gophercloud/gophercloud/openstack/*` packages.
2. **Test OpenStack contract** - Verify response format, fields, error codes match OpenStack spec.
3. **Cleanup resources** - Use `defer` to delete created resources, even on test failure.
4. **Skip if not running** - Use `SkipIfLightstackNotRunning(t)` to avoid false CI failures.
5. **Descriptive names** - Use `Test{Service}{Action}_Contract` naming (e.g., `TestKeystoneCreateUser_Contract`).

### Gophercloud Packages

- **Keystone**: `github.com/gophercloud/gophercloud/openstack/identity/v3/{users,projects,roles}`
- **Nova**: `github.com/gophercloud/gophercloud/openstack/compute/v2/{servers,flavors}`
- **Neutron**: `github.com/gophercloud/gophercloud/openstack/networking/v2/{networks,subnets,ports}`
- **Cinder**: `github.com/gophercloud/gophercloud/openstack/blockstorage/v3/{volumes,snapshots}`
- **Glance**: `github.com/gophercloud/gophercloud/openstack/imageservice/v2/{images,members}`

## Test Coverage

Current endpoint coverage per service (implemented vs. covered, including the list of
endpoints with zero coverage) is tracked in
[docs/testing/BLUEPRINT_TEST_COVERAGE.md](../../docs/testing/BLUEPRINT_TEST_COVERAGE.md) —
consult that matrix instead of any older per-run count in this repo. A machine-generated
CLI conformance report (`test/cli/results/`, produced by `make cli-coverage`) extends this
coverage tracking to the `openstack` CLI surface.

The contract suite is a **soft gate** with an **85% pass-rate floor**; per-command status
comes from the CLI conformance suite above. The last frozen contract run was **223 of 233
tests passing (95.7%) on 2026-03-30** — a historical snapshot, not the current pass rate:
[docs/testing/CONTRACT_TESTS_FINAL.md](../../docs/testing/CONTRACT_TESTS_FINAL.md).

## Validation Gates

Every PR that adds/modifies an endpoint must:
1. ✅ Include contract test using gophercloud
2. ✅ Confirm RED (test fails before implementation)
3. ✅ Confirm GREEN (test passes after implementation)
4. ✅ Pass schema validation
5. ✅ Pass integration tests (no regressions)

## Integration with TDD at Scale

Contract tests are **Tier 1** validation (per Implementation Plan):
- **Tier 1**: Contract tests (gophercloud) - mandatory per endpoint
- **Tier 2**: Integration tests (bash scripts) - batch validation per wave
- **Tier 3**: Schema validation (automated) - runs on all tests

Timeline per endpoint: ~2 hours (write test 30min, confirm RED 2min, review 10min, implement 60-90min, confirm GREEN 2min).

## Troubleshooting

**Test fails with "connection refused"**:
- Check Lightstack is running: `curl http://localhost:35357/v3`
- Check environment variables: `echo $OS_AUTH_URL`

**Test fails with "401 Unauthorized"**:
- Check credentials: `openstack token issue`
- Verify JWT secret matches in config

**Test fails with "404 Not Found"**:
- Expected for new endpoints (RED state)
- Implement endpoint, then re-run test (should turn GREEN)

**Test passes but real OpenStack SDK fails**:
- This indicates an API compatibility bug
- File an issue and add contract test to reproduce

## Resources

- OpenStack API Reference: https://docs.openstack.org/api-ref/
- Gophercloud Documentation: https://github.com/gophercloud/gophercloud
- SPEC-000 Compliance: [docs/specs/000-api-compliance/README.md](../../docs/specs/000-api-compliance/README.md)
- Test Coverage Matrix: [docs/testing/BLUEPRINT_TEST_COVERAGE.md](../../docs/testing/BLUEPRINT_TEST_COVERAGE.md)

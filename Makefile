.PHONY: build run test lint chart-test test-compose-identity test-compose-kvm clean install-deps install-tools install-helm migrate migration-fragment migrations-freeze db-up db-down build-ebpf bench bench-quick horizon-chart-sync horizon-chart-check test-horizon-ui test-cli cli-coverage test-terraform build-with-ebpf test-contract test-integration test-multi-tenant test-performance test-errors test-all dev fmt install-ebpf-tools help

# Build variables
BINARY_NAME=lightstack
BUILD_DIR=bin
VERSION?=$(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
LDFLAGS=-ldflags "-X main.Version=$(VERSION)"
TOOLS_BIN_DIR=$(CURDIR)/.tools/bin
GOLANGCI_LINT=$(TOOLS_BIN_DIR)/golangci-lint
# PostgreSQL package binaries share their test database; SQLite has one file per package.
TEST_PACKAGE_FLAGS=$(if $(filter postgres://% postgresql://%,$(LIGHTSTACK_TEST_DB_URL)),-p 1,)
export PATH := $(TOOLS_BIN_DIR):$(PATH)
HELM_VERSION := v3.22.1
HELM_UNITTEST_VERSION := v1.2.1
HELM_INSTALLER_COMMIT := d6c1a0e4027caa6abc7892e7ea9f0cda7447baa3
HELM_INSTALLER_SHA256 := e4a604efcff328eef2b2c7e67445d609f333e3875b34420ebf4e5ae379d259bb

# Database variables
POSTGRES_VERSION?=18
# Development-only defaults. Do NOT use in production.
# Production should set DB_URL via environment variable with sslmode=require.
DB_URL?=postgres://lightstack:secret@localhost:5432/lightstack?sslmode=disable

# Build the server and the migration tool: the scripts that install or upgrade a node run both
build:
	@echo "Building $(BINARY_NAME) and $(BINARY_NAME)-migrate..."
	@mkdir -p $(BUILD_DIR)
	CGO_ENABLED=0 go build $(LDFLAGS) -o $(BUILD_DIR)/$(BINARY_NAME) ./cmd/lightstack
	CGO_ENABLED=0 go build $(LDFLAGS) -o $(BUILD_DIR)/$(BINARY_NAME)-migrate ./cmd/lightstack-migrate

# Build eBPF programs
build-ebpf:
	@echo "Building eBPF programs..."
	@which clang > /dev/null || (echo "ERROR: clang not found. Install with: apt-get install clang llvm libbpf-dev" && exit 1)
	clang -O2 -target bpf -c pkg/networking/ebpf/secgroup.c -o pkg/networking/ebpf/secgroup.o
	@echo "eBPF program compiled: pkg/networking/ebpf/secgroup.o"

# Build with eBPF support
build-with-ebpf: build-ebpf build
	@echo "Built Lightstack with eBPF support"

# Run the application
run: build
	@echo "Starting lightstack..."
	# The dev escape hatch: the shipped config carries the well-known default
	# JWT secret, which the binary refuses without this (review S2). `make run`
	# is a local-development target only — production deployments set a real
	# keystone.jwt_secret (or LIGHTSTACK_JWT_SECRET) and never set this.
	LIGHTSTACK_ALLOW_INSECURE_DEFAULT_SECRET=1 \
		./$(BUILD_DIR)/$(BINARY_NAME) --config config/lightstack.yaml --migrations migrations

# Install dependencies
install-deps:
	@echo "Installing dependencies..."
	go mod download
	go mod tidy
	cd tools && go mod download

# Run tests. Scratch-database creation in internal/database gets its own step to avoid
# stretching other packages past their deadlines when they run on the same PostgreSQL server.
# -count=1 disables Go's test cache. Without it a run that once passed keeps reporting
# "ok (cached)" after the environment changes — TestMain's os.Getenv does not re-execute
# on a cache hit — so this gate could exit 0 on code that crashes. Kept above the recipe
# so make does not echo it on every run.
test:
	@echo "Running unit tests (excludes test/contract — use 'make test-contract' for those)..."
	go test -count=1 -v ./internal/database/...
	go test -count=1 -v $(TEST_PACKAGE_FLAGS) $$(go list ./... | grep -v '/test/contract' | grep -v '/internal/database$$')

# Run contract tests (requires Lightstack to be running)
test-contract:
	@echo "Running contract tests..."
	@echo "Checking Lightstack is running..."
	@curl -s http://localhost:35357/v3 > /dev/null || (echo "ERROR: Lightstack not running. Run 'docker compose -f deployments/docker-compose.yml up -d' or 'make run' first." && exit 1)
	@echo "Running gophercloud contract tests..."
	LIGHTSTACK_DB_URL="$${LIGHTSTACK_DB_URL:-postgres://lightstack:secret@localhost:5432/lightstack?sslmode=disable}" \
		go test -v ./test/contract/... -timeout 5m

# Run integration tests (requires Lightstack to be running)
test-integration:
	@echo "Running integration tests..."
	@echo "Checking Lightstack is running..."
	@curl -s http://localhost:35357/v3 > /dev/null || (echo "ERROR: Lightstack not running. Run 'docker compose -f deployments/docker-compose.yml up -d' first." && exit 1)
	@echo "Running integration test suite..."
	@bash test/integration_test.sh

# Run multi-tenancy tests
test-multi-tenant:
	@echo "Running multi-tenancy tests..."
	@echo "Checking Lightstack is running..."
	@curl -s http://localhost:35357/v3 > /dev/null || (echo "ERROR: Lightstack not running." && exit 1)
	@bash test/multi_tenant_test.sh

# Run performance tests
test-performance:
	@echo "Running performance tests..."
	@echo "Checking Lightstack is running..."
	@curl -s http://localhost:35357/v3 > /dev/null || (echo "ERROR: Lightstack not running." && exit 1)
	@bash test/performance_test.sh

# Run the Horizon create/write UI regression probe (SPEC-020, cloud-storage#533)
# Checks the API surface Horizon's create flows load before enabling a control, then
# replays the create requests they send (SC-001 - SC-004) and removes what it made. CI's
# integration job runs it. Retarget with KEYSTONE_URL / NOVA_URL / NEUTRON_URL /
# CINDER_URL / GLANCE_URL; the plain compose stack is enough since these are API checks,
# no browser needed.
test-horizon-ui:
	@echo "Running Horizon create-UI regression probe..."
	@echo "Checking Lightstack is running..."
	@curl -s "$${KEYSTONE_URL:-http://localhost:35357}/v3" > /dev/null || (echo "ERROR: Lightstack not running at $${KEYSTONE_URL:-http://localhost:35357}. Run 'docker compose -f deployments/docker-compose.yml up -d' first." && exit 1)
	@bash test/horizon_create_ui_test.sh

# Run error handling tests
test-errors:
	@echo "Running error handling tests..."
	@echo "Checking Lightstack is running..."
	@curl -s http://localhost:35357/v3 > /dev/null || (echo "ERROR: Lightstack not running." && exit 1)
	@bash test/error_handling_test.sh

# Check that the Compose stacks' database identity is overridable (cloud-storage#575).
# Renders each stack with `compose config`; no containers started, no running Lightstack.
test-compose-identity:
	@echo "Running Compose database-identity tests..."
	@docker compose version >/dev/null 2>&1 || (echo "ERROR: 'docker compose' not found." && exit 1)
	@bash test/compose_db_identity_test.sh

# Check that the KVM Compose stack mounts the whole state root at the same path inside and out,
# with the root, the config directory and the database URL overridable, so one file runs either
# backend (SPEC-028), and that the turnkey stack mounts the host's /run/netns and /lib/modules
# (SPEC-033 T246). Renders the stacks; nothing is started.
test-compose-kvm:
	@echo "Running KVM Compose stack tests..."
	@docker compose version >/dev/null 2>&1 || (echo "ERROR: 'docker compose' not found." && exit 1)
	@bash test/compose_kvm_state_test.sh
	@bash test/compose_turnkey_mounts_test.sh

# Run the OpenStack CLI conformance suite against this checkout's binary.
# Rebuild every time and force the isolated binary-test Compose stack so a
# pre-existing server cannot make the target validate stale code.
test-cli: build
	@echo "Running OpenStack CLI conformance suite..."
	@bash test/cli/bin/run.sh --force-compose

# CLI conformance coverage gate (SPEC-031): cross-reference manifest/*.json
# with results/results.json; fails on untested/failed/skipped tier A+B
# commands. Run after test-cli (or a CI job that stores its results there).
cli-coverage:
	@echo "Checking CLI conformance coverage..."
	@bash test/cli/bin/coverage.sh

# Run the Terraform provider conformance module (SPEC-031) against a running
# lightstack server. Requires terraform and network access to the provider
# registry on first run.
test-terraform:
	@echo "Running Terraform conformance tests..."
	@bash test/terraform/run.sh

# Run Helm chart tests (helm lint + template + unittest; no cluster or running Lightstack needed)
chart-test:
	@echo "Running Helm chart tests (lint + template + unittest)..."
	@command -v helm >/dev/null 2>&1 || (echo "ERROR: helm not found. Run 'make install-tools' first." && exit 1)
	@helm plugin list 2>/dev/null | grep -q '^unittest' || (echo "ERROR: helm-unittest plugin not found. Run 'make install-tools' first." && exit 1)
	@bash charts/lightstack/ci/run-tests.sh
	@$(MAKE) --no-print-directory horizon-chart-check
	@echo "Linting + rendering + unit-testing the Horizon chart (charts/horizon)..."
	@helm lint charts/horizon
	@helm template verify charts/horizon >/dev/null
	@helm unittest charts/horizon

# Sync the Horizon chart's bundled config from the canonical source.
# Helm's .Files is scoped to the chart directory (helm package only bundles chart files), so
# charts/horizon/files/* MUST be a copy of deployments/horizon-config/* -- it cannot
# reference the sibling dir. Re-run whenever horizon-config/* changes: the 3 apache/config files
# are copied verbatim; local_settings gets the 3 SPEC-018 env-driven edits (OPENSTACK_HOST,
# AVAILABLE_REGIONS, MEMCACHED_LOCATION) re-applied so the chart repoints Horizon at the
# in-cluster lightstack + memcached Services. DEBUG needs no substitution here: local_settings reads it
# from HORIZON_DEBUG and defaults to False, so the chart is safe by default and only the dev
# docker-compose file opts into True.
# Overridable so horizon-chart-check can render into a temp dir and diff without
# touching the working tree.
HORIZON_CHART_FILES ?= charts/horizon/files

horizon-chart-sync:
	@echo "Syncing $(HORIZON_CHART_FILES)/ from deployments/horizon-config/ ..."
	@mkdir -p $(HORIZON_CHART_FILES)
	cp deployments/horizon-config/config.json $(HORIZON_CHART_FILES)/config.json
	cp deployments/horizon-config/apache/ports.conf $(HORIZON_CHART_FILES)/ports.conf
	cp deployments/horizon-config/apache/horizon-nolist.conf $(HORIZON_CHART_FILES)/horizon-nolist.conf
	sed -e 's|^OPENSTACK_HOST = "lightstack".*|OPENSTACK_HOST = os.environ.get("OPENSTACK_HOST", "lightstack")|' -e "s|('http://lightstack:35357/v3', 'RegionOne'),|(OPENSTACK_KEYSTONE_URL, 'RegionOne'),|" -e "s|'LOCATION': 'memcached:11211',|'LOCATION': os.environ.get('MEMCACHED_LOCATION', 'memcached:11211'),|" deployments/horizon-config/local_settings > $(HORIZON_CHART_FILES)/local_settings
	@echo "Synced. Review with: git diff $(HORIZON_CHART_FILES)/"

# Fail if charts/horizon/files/ is stale relative to deployments/horizon-config/.
# Non-destructive on purpose: re-renders into a temp dir and diffs, so it never rewrites the
# working tree and gives no false failures on a dirty checkout. Run by chart-test (and so by CI).
horizon-chart-check:
	@tmp=$$(mktemp -d) && trap 'rm -rf "$$tmp"' EXIT && \
		$(MAKE) --no-print-directory horizon-chart-sync HORIZON_CHART_FILES="$$tmp" >/dev/null && \
		if diff -ru charts/horizon/files "$$tmp" >/dev/null; then \
			echo "horizon-chart files/ is in sync with deployments/horizon-config/"; \
		else \
			echo "ERROR: charts/horizon/files/ is stale:"; \
			diff -ru charts/horizon/files "$$tmp" || true; \
			echo "Run 'make horizon-chart-sync' and commit the result."; \
			exit 1; \
		fi

# Run all tests (unit + chart + contract + integration + performance)
test-all: test chart-test test-contract test-integration test-multi-tenant test-errors test-horizon-ui test-performance
	@echo ""
	@echo "All tests completed!"

# Clean build artifacts
clean:
	@echo "Cleaning..."
	rm -rf $(BUILD_DIR)

# Run comprehensive performance benchmarks (Sprint 69)
bench:
	@echo "Running comprehensive performance benchmarks..."
	@echo "Checking Lightstack is running..."
	@curl -s http://localhost:35357/v3 > /dev/null || (echo "ERROR: Lightstack not running. Run 'docker compose -f deployments/docker-compose.yml up -d' first." && exit 1)
	@bash test/benchmark/run_benchmarks.sh

# Run quick benchmarks (Go only, no k6)
bench-quick:
	@echo "Running quick Go benchmarks..."
	@echo "Cache benchmarks:"
	@go test -bench=BenchmarkCache -benchmem -benchtime=5s ./test/benchmark/ || echo "Skipped (Redis not available)"
	@echo ""
	@echo "Database benchmarks:"
	@go test -bench=BenchmarkDatabase -benchmem -benchtime=5s ./test/benchmark/ || echo "Skipped (PostgreSQL not available)"

# Run database migrations manually, on the backend DB_URL selects (postgres:// or sqlite:///…).
# Through lightstack-migrate: golang-migrate's migrate CLI cannot read the folder's per-backend views.
migrate:
	@echo "Running migrations..."
	LIGHTSTACK_DB_URL="$(DB_URL)" go run ./cmd/lightstack-migrate up -migrations migrations

# A schema change between releases is a fragment pair in migrations/next/, named by its UTC creation
# time, ticket and purpose instead of a number (SPEC-032, migrations/README.md). Both files start
# empty; rename them to .postgres/.sqlite pairs for a backend-specific change.
migration-fragment:
	@test -n "$(TICKET)" && test -n "$(NAME)" || { echo "usage: make migration-fragment TICKET=<issue number> NAME=<purpose, e.g. add-volume-note>"; exit 1; }
	@echo "$(TICKET)" | grep -Eqx '[0-9]+' || { echo "TICKET must be the issue number: $(TICKET)"; exit 1; }
	@echo "$(NAME)" | grep -Eqx '[a-z0-9]+(-[a-z0-9]+)*' || { echo "NAME must be lower-case words joined by '-': $(NAME)"; exit 1; }
	@base=migrations/next/$$(date -u +%Y%m%d%H%M%S)-$(TICKET)-$(NAME); \
	for part in up down; do \
		test ! -e $$base.$$part.sql || { echo "$$base.$$part.sql exists already; nothing created"; exit 1; }; \
	done; \
	set -C; for part in up down; do : > $$base.$$part.sql || exit 1; echo $$base.$$part.sql; done

# Freeze migrations/next/ into the release migration NNN_<RELEASE> (SPEC-032): run on main when cutting
# the release, commit the result, then tag. A v* tag that still carries fragments fails CI.
migrations-freeze:
	@test -n "$(RELEASE)" || { echo "usage: make migrations-freeze RELEASE=v<semver>, e.g. RELEASE=v0.7.0"; exit 1; }
	go run ./cmd/lightstack-migrate freeze -migrations migrations $(RELEASE)

# Start PostgreSQL in Docker (for development)
db-up:
	@echo "Starting PostgreSQL..."
	docker run -d --name lightstack-postgres \
		-e POSTGRES_DB=lightstack \
		-e POSTGRES_USER=lightstack \
		-e POSTGRES_PASSWORD=secret \
		-p 5432:5432 \
		postgres:$(POSTGRES_VERSION)
	@echo "Waiting for PostgreSQL to be ready..."
	@sleep 3

# Stop PostgreSQL
db-down:
	@echo "Stopping PostgreSQL..."
	docker stop lightstack-postgres || true
	docker rm lightstack-postgres || true

# Run with hot reload (requires air: go install github.com/cosmtrek/air@latest)
dev:
	@echo "Starting development mode with hot reload..."
	air

# Format code
fmt:
	@echo "Formatting code..."
	go fmt ./...

# Lint code (golangci-lint is pinned in the isolated tools module)
lint: $(GOLANGCI_LINT)
	@echo "Linting code..."
	$(GOLANGCI_LINT) run ./...

$(GOLANGCI_LINT): tools/go.mod tools/go.sum
	@mkdir -p $(TOOLS_BIN_DIR)
	cd tools && go build -o $(GOLANGCI_LINT) github.com/golangci/golangci-lint/v2/cmd/golangci-lint

# Install the same verified Helm and unittest versions locally and in CI.
# Keep binaries in the checkout's tools directory; no system Helm or sudo required.
install-helm:
	@mkdir -p "$(TOOLS_BIN_DIR)"
	@set -eu; installer=$$(mktemp); trap 'rm -f "$$installer"' EXIT; \
		curl -fsSL -o "$$installer" "https://raw.githubusercontent.com/helm/helm/$(HELM_INSTALLER_COMMIT)/scripts/get-helm-3"; \
		echo "$(HELM_INSTALLER_SHA256)  $$installer" | shasum -a 256 --check -; \
		HELM_INSTALL_DIR="$(TOOLS_BIN_DIR)" USE_SUDO=false bash "$$installer" --version "$(HELM_VERSION)"
	@set -eu; installed=$$(helm plugin list | awk '$$1 == "unittest" { print $$2 }'); \
		if [ "$$installed" != "$(HELM_UNITTEST_VERSION:v%=%)" ] || ! helm unittest --help >/dev/null 2>&1; then \
			if [ -n "$$installed" ]; then helm plugin uninstall unittest; fi; \
			helm plugin install https://github.com/helm-unittest/helm-unittest --version "$(HELM_UNITTEST_VERSION)"; \
		fi
	@helm version --short

# Install development tools (Go tools + Helm + the helm-unittest plugin for chart tests)
install-tools: $(GOLANGCI_LINT) install-helm
	@echo "Installing development tools..."
	go install github.com/air-verse/air@latest

# Install eBPF development tools (Linux only)
install-ebpf-tools:
	@echo "Installing eBPF development tools..."
	@echo "NOTE: This requires Linux. On macOS/Windows, Lightstack runs in stub mode."
	@if [ "$$(uname)" = "Linux" ]; then \
		echo "Installing clang, llvm, libbpf-dev..."; \
		sudo apt-get update && sudo apt-get install -y clang llvm libbpf-dev linux-headers-$$(uname -r); \
		go get github.com/cilium/ebpf@latest; \
		echo "eBPF tools installed successfully"; \
	else \
		echo "Not on Linux - eBPF tools not needed for stub mode"; \
	fi

# Show help
help:
	@echo "Lightstack Makefile targets:"
	@echo "  build            - Build the binary"
	@echo "  build-ebpf       - Compile eBPF programs (Linux only)"
	@echo "  build-with-ebpf  - Build binary with eBPF support"
	@echo "  run              - Build and run the application"
	@echo "  test             - Run unit tests"
	@echo "  test-contract    - Run contract tests (requires Lightstack running)"
	@echo "  test-integration - Run integration tests"
	@echo "  test-multi-tenant - Run multi-tenancy isolation tests"
	@echo "  test-performance - Run performance and load tests"
	@echo "  test-errors      - Run error handling tests"
	@echo "  test-horizon-ui  - Run the Horizon create-UI regression probe (requires Lightstack running)"
	@echo "  chart-test       - Run Helm chart tests (lint + template + unittest; no cluster)"
	@echo "  horizon-chart-sync - Sync charts/horizon files/ from deployments/horizon-config/"
	@echo "  horizon-chart-check - Fail if that synced copy is stale (non-destructive; run by chart-test)"
	@echo "  test-all         - Run all test suites"
	@echo "  clean            - Remove build artifacts"
	@echo "  install-deps     - Install Go dependencies"
	@echo "  migrate        - Run database migrations"
	@echo "  migration-fragment TICKET=<n> NAME=<purpose> - Create an empty schema-change fragment pair in migrations/next/"
	@echo "  migrations-freeze RELEASE=v<semver> - Freeze migrations/next/ into the release's migration (on main, when cutting a release)"
	@echo "  db-up          - Start PostgreSQL in Docker"
	@echo "  db-down        - Stop PostgreSQL container"
	@echo "  dev            - Run with hot reload (requires air)"
	@echo "  fmt            - Format code"
	@echo "  lint           - Lint code"
	@echo "  install-helm   - Install pinned Helm and helm-unittest in .tools/bin"
	@echo "  install-tools  - Install dev tools (Go tools + Helm + helm-unittest plugin)"
	@echo "  install-ebpf-tools - Install eBPF development tools (Linux only)"

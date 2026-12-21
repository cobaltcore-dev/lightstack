# Horizon Dashboard Deployment Guide

**Lightstack Version**: Unreleased (post-v0.6.1)
**Last Updated**: 2026-12-21
**Status**: Evaluation and proof-of-concept deployment; configure real secrets before exposing services

Lightstack serves 2026.2 Hibiscus or 2026.1 Gazpacho, selected by `api_version`.
The bundled Horizon image is Flamingo 2025.2. The
[compatibility report](compatibility/HORIZON_COMPATIBILITY_REPORT.md) records the tested
browser workflows and remaining limitations; the API release and the Horizon image
version are separate settings.

## Prerequisites

- Docker with Compose, a running Lightstack cloud for the standalone option, and its
  admin or tenant credentials.
- Network connectivity from Horizon to Keystone and the other catalog endpoints.
- About 2 GB RAM for Horizon and a free host HTTP port. The Kolla image may need
  AMD64 emulation on an ARM64 Docker host.

## Deployment Options

### Unified Stack

For a new API/dashboard evaluation, use the shipped Compose stack and its complete
Apache/Kolla configuration assets:

```bash
git clone https://github.com/cobaltcore-dev/lightstack.git
cd lightstack
export LIGHTSTACK_JWT_SECRET="$(openssl rand -base64 32)"
export HORIZON_SECRET_KEY="$(openssl rand -hex 32)"
docker compose -f deployments/docker-compose-horizon.yml up -d
```

Open **http://localhost/dashboard**. The shipped development identity is user `admin`,
password `secret`, domain `Default` and project `default`. Change credentials before
exposing the deployment. See [UNIFIED_DEPLOYMENT.md](UNIFIED_DEPLOYMENT.md) for the full flow.
This is the stub compute/networking stack; the real-mode noVNC proxy is deployed separately.

### Standalone Horizon for an Existing Cloud

Run from the cloned repository root. Copy the shipped assets into a separate directory
so this deployment can set its own backend without changing the unified stack:

```bash
cp -R deployments/horizon-config deployments/horizon-standalone-config
export HORIZON_SECRET_KEY="$(openssl rand -hex 32)"
export HORIZON_HTTP_PORT=8080
# For a cloud in the plain Docker stack, inspect and select its existing network:
docker inspect lightstack --format '{{json .NetworkSettings.Networks}}'
export LIGHTSTACK_HORIZON_NETWORK=deployments_lightstack-network
```

If using the plain Docker stack on that network, leave `OPENSTACK_HOST = "lightstack"`
in the copied `local_settings`. For a binary or host-networked KVM cloud, create a
network for Horizon, select it, and change the copied setting to
`OPENSTACK_HOST = "host.docker.internal"` (or a host/IP reachable from the container):

```bash
docker network create lightstack-horizon-standalone
export LIGHTSTACK_HORIZON_NETWORK=lightstack-horizon-standalone
```

Create `deployments/docker-compose-horizon-standalone.yml` with:

```yaml
services:
  memcached:
    image: memcached:1.6-alpine
    command: memcached -m 64
    networks: [lightstack-network]
    restart: unless-stopped
  horizon:
    image: quay.io/openstack.kolla/horizon:2025.2-ubuntu-noble
    platform: linux/amd64
    ports:
      - "${HORIZON_HTTP_PORT:-8080}:80"
    environment:
      KOLLA_INSTALL_TYPE: source
      KOLLA_CONFIG_STRATEGY: COPY_ALWAYS
      SECRET_KEY: "${HORIZON_SECRET_KEY:?Set a persistent Horizon secret key}"
      HORIZON_DEBUG: "False"
      HORIZON_ALLOWED_HOSTS: "${HORIZON_ALLOWED_HOSTS:-*}"
    extra_hosts:
      - "host.docker.internal:host-gateway"
    volumes:
      - ./horizon-standalone-config/config.json:/var/lib/kolla/config_files/config.json:ro
      - ./horizon-standalone-config/local_settings:/var/lib/kolla/config_files/local_settings:ro
      - ./horizon-standalone-config/apache/ports.conf:/var/lib/kolla/config_files/ports.conf:ro
      - ./horizon-standalone-config/apache/horizon-nolist.conf:/var/lib/kolla/config_files/horizon-nolist.conf:ro
      - horizon-static:/var/lib/kolla/venv/lib/python3.12/site-packages/static
      - horizon-logs:/var/log/kolla/horizon
    networks: [lightstack-network]
    depends_on: [memcached]
    restart: unless-stopped
    healthcheck:
      test: [CMD, curl, -f, "http://localhost/dashboard/auth/login/"]
      interval: 30s
      timeout: 10s
      retries: 5
      start_period: 60s
networks:
  lightstack-network:
    external: true
    name: "${LIGHTSTACK_HORIZON_NETWORK:?Select a network reachable from the cloud}"
volumes:
  horizon-static: {}
  horizon-logs: {}
```

```bash
docker compose -p lightstack-horizon-standalone \
  -f deployments/docker-compose-horizon-standalone.yml up -d
docker compose -p lightstack-horizon-standalone \
  -f deployments/docker-compose-horizon-standalone.yml ps
```

Open **http://localhost:8080/dashboard** and use the existing cloud's credentials.
The four configuration mounts include the Apache overrides the Kolla image needs;
use the Python 3.12 static path that its shipped `config.json` names.

## Configuration Details

Persist `HORIZON_SECRET_KEY` securely and reuse it for every worker and container
recreation. The copied settings read `SECRET_KEY` from the environment. Generating a
random key when settings import gives Apache workers different keys and causes
intermittent CSRF/session failures. Recreate Horizon after environment changes:

```bash
docker compose -p lightstack-horizon-standalone \
  -f deployments/docker-compose-horizon-standalone.yml up -d --no-deps --force-recreate horizon
```

The seeded default role is `member`. Horizon's compute API-version setting is integer
`2`, not `2.1`. Use the shipped settings as the reference rather than replacing them
with a minimal Kolla configuration.

## Console Access

Horizon displays the URL Nova returns. Real noVNC access needs a real-mode Lightstack
and its proxy; the stub stack has no guest console. See
[SINGLE_NODE_DEPLOYMENT.md](SINGLE_NODE_DEPLOYMENT.md) and
[the chart](../charts/lightstack/README.md) for the host/proxy requirements.

## Troubleshooting

- Inspect `docker compose ... logs horizon` for Apache/Kolla errors and confirm all four
  files are mounted from the copied directory.
- Check that the selected Docker network reaches the cloud and that `OPENSTACK_HOST` in
  the copied settings resolves there. Test Keystone at `http://<host>:35357/v3`.
- For login errors, domain names are case-sensitive (`Default`), and the password must
  match the running cloud. For intermittent CSRF failures, check that every worker uses
  the same persistent `SECRET_KEY`.
- Use the [compatibility report](compatibility/HORIZON_COMPATIBILITY_REPORT.md) for known
  UI limits; a passing health endpoint does not verify every browser workflow.

## Security Best Practices

Before exposing Horizon, configure real cloud credentials, a persistent Horizon key,
restricted `HORIZON_ALLOWED_HOSTS`, TLS termination, and secure session/CSRF cookies in
the copied settings. See [OPERATIONS.md](OPERATIONS.md#security) for token rotation and
[KEYSTONE_AUTH_FLOW.md](KEYSTONE_AUTH_FLOW.md) for authentication and revocation behavior.

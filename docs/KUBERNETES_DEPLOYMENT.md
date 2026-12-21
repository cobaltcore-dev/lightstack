# Kubernetes Deployment Guide

Lightstack runs as a single binary serving all OpenStack services, making it straightforward to deploy on Kubernetes. This guide covers manual manifests and Helm chart deployment.

## Prerequisites

- Kubernetes 1.28+
- kubectl configured for your cluster
- Helm 3.x (for Helm deployment)
- PostgreSQL 19+ (external or in-cluster)
- A container image in a registry your cluster can pull. Supply your own image by building and pushing it:
  ```bash
  export LIGHTSTACK_IMAGE_REPOSITORY=registry.example.com/your-team/lightstack
  export LIGHTSTACK_IMAGE_TAG=dev
  docker build -t "$LIGHTSTACK_IMAGE_REPOSITORY:$LIGHTSTACK_IMAGE_TAG" -f build/package/Dockerfile .
  docker push "$LIGHTSTACK_IMAGE_REPOSITORY:$LIGHTSTACK_IMAGE_TAG"
  ```
  (See [QUICKSTART.md Path D](QUICKSTART.md#path-d--helm-chart-kubernetes) for the containerized flow; use your own image repository — installation does not depend on a future release pipeline.)

## Architecture

Lightstack deploys as a single pod running 7 HTTP listeners on different ports:

| Service | Port | Purpose |
|---------|------|---------|
| Keystone | 35357 | Identity & authentication |
| Nova | 8774 | Compute |
| Neutron | 9696 | Networking |
| Cinder | 8776 | Block storage |
| Glance | 9292 | Images |
| Placement | 8778 | Allocation (stub) |
| Metadata | 8775 | EC2-compatible metadata |

Control-plane records live in the database. Local storage mode also writes image and volume data outside it; persist that data and choose shared backends before scaling across nodes.

---

## Quick Start with Manifests

Apply all resources in order, or combine them into a single file separated by `---`.

### Namespace

```yaml
apiVersion: v1
kind: Namespace
metadata:
  name: lightstack
```

### Secret

Sensitive values (database password, JWT secret and bootstrap admin password) belong in Secrets.
The full configuration is a Secret because the admin password has no environment override.

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: lightstack-secrets
  namespace: lightstack
type: Opaque
stringData:
  jwt-secret: "replace-with-a-random-256-bit-value"
  db-password: "replace-with-your-db-password"
```

Generate a strong JWT secret:

```bash
openssl rand -hex 32
```

### Configuration Secret

The configuration Secret carries the full `lightstack.yaml` configuration. The database URL and JWT secret are injected at runtime via environment variables (the application reads `LIGHTSTACK_DB_URL` and `LIGHTSTACK_JWT_SECRET` when present, overriding the config file values) — so the configuration file itself contains **neither**: Kubernetes expands `$(VAR)` only in container `env:` values, never in ConfigMap data, and the Lightstack loader performs no `${...}` expansion either, so anything left in the file is used verbatim.

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: lightstack-config
  namespace: lightstack
type: Opaque
stringData:
  lightstack.yaml: |
    database:
      # No url: here — LIGHTSTACK_DB_URL supplies it (see the Deployment env)
      max_connections: 50
      min_connections: 2
      max_conn_lifetime: 1h
      max_conn_idle_time: 10m
      health_check_period: 30s

    keystone:
      port: 35357
      # No jwt_secret: here — LIGHTSTACK_JWT_SECRET supplies it
      token_ttl: 24h
      admin_user: admin
      # Substitute a real value before applying (or wire a Secret + env into
      # your own rendering) — the well-known default must not reach a real
      # deployment.
      admin_password: "CHANGE_ME_before_applying"

    compute:
      node_id: auto
      tunnel_ip: auto
      vxlan_port: 4789
      heartbeat_interval: 30s

    nova:
      port: 8774
      libvirt_uri: "qemu:///system"
      default_flavor: m1.small
      libvirt_mode: stub

    neutron:
      port: 9696
      dhcp_lease_time: 24h
      iptables_enabled: false
      networking_mode: stub
      security_group_mode: stub
      vxlan_enabled: false
      vni_range_start: 1000
      vni_range_end: 10000
      coordination_poll_interval: 1s
      vxlan_mtu: 1450

    cinder:
      port: 8776
      storage_mode: local

    glance:
      port: 9292
      storage_mode: local
      s3_region: us-east-1

    server:
      cors_allowed_origins:
        - "https://horizon.example.com"

    logging:
      level: info
      format: json

    cache:
      enabled: false
```

Key settings to adjust before deploying:

| Setting | Description |
|---------|-------------|
| `LIGHTSTACK_DB_URL` (Deployment env) | Point at your PostgreSQL instance — the configuration Secret carries no `database.url`; the Deployment's env builds the DSN from the secret-backed `DB_PASSWORD` |
| `nova.libvirt_mode` | `stub` (dev) or `real` (Linux with KVM) |
| `neutron.networking_mode` | `stub` (dev) or `iptables` (Linux with privileges) |
| `cinder.storage_mode` | `stub`, `local`, `rbd`, or `local,rbd` |
| `glance.storage_mode` | `stub`, `local`, `s3`, or `local,s3` (`rbd`/`local,rbd` accepted but RBD ops are unimplemented placeholders) |
| `server.cors_allowed_origins` | Your actual Horizon URL(s) |

### PersistentVolumeClaim (local storage mode)

Apply this PVC before the Deployment. The default manifest uses local Cinder/Glance
backing and one pod; a pod replacement must retain its files.

```yaml
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: lightstack-storage
  namespace: lightstack
spec:
  accessModes:
    - ReadWriteOnce
  storageClassName: standard
  resources:
    requests:
      storage: 50Gi
```

`ReadWriteOnce` permits read/write mounts on one node, not necessarily one pod.
It does not coordinate local backing across replicas. This example uses one pod and
`Recreate`. For multiple nodes, use the chart's multi-node topology with shared
Glance S3/Cinder RBD and its networking requirements.

### Deployment

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: lightstack
  namespace: lightstack
  labels:
    app: lightstack
spec:
  replicas: 1
  selector:
    matchLabels:
      app: lightstack
  strategy:
    # One local-storage pod; avoid a rolling-update overlap on the same PVC.
    type: Recreate
  template:
    metadata:
      labels:
        app: lightstack
      annotations:
        # NOTE: no /metrics endpoint exists yet — Lightstack exposes no
        # Prometheus scrape target as of v0.6.x (planned; see
        # OPERATIONS.md "Monitoring"). These annotations are left as the
        # shape a future deployment will take, but a Prometheus server
        # scraping them today gets nothing.
        prometheus.io/scrape: "false"
    spec:
      # Run migrations as an init container so the main container
      # only starts once the schema is current.
      initContainers:
        - name: migrate
          image: <registry>/lightstack:<tag>   # built and pushed in Prerequisites
          command: ["/app/lightstack-migrate", "up"]
          env:
            # DB_PASSWORD must be defined before LIGHTSTACK_DB_URL: Kubernetes
            # expands $(VAR) references in dependent env vars in definition
            # order, so the reverse order leaves the literal "$(DB_PASSWORD)"
            # in the DSN.
            - name: DB_PASSWORD
              valueFrom:
                secretKeyRef:
                  name: lightstack-secrets
                  key: db-password
            - name: LIGHTSTACK_DB_URL
              value: "postgres://lightstack:$(DB_PASSWORD)@postgres.lightstack.svc.cluster.local:5432/lightstack?sslmode=disable"
      containers:
        - name: lightstack
          image: <registry>/lightstack:<tag>   # built and pushed in Prerequisites
          # Override the default CMD to skip the built-in migration step
          # (init container already ran it).
          command: ["/app/lightstack", "--config", "/app/config/lightstack.yaml"]
          ports:
            - name: keystone
              containerPort: 35357
              protocol: TCP
            - name: nova
              containerPort: 8774
              protocol: TCP
            - name: neutron
              containerPort: 9696
              protocol: TCP
            - name: cinder
              containerPort: 8776
              protocol: TCP
            - name: glance
              containerPort: 9292
              protocol: TCP
            - name: placement
              containerPort: 8778
              protocol: TCP
            - name: metadata
              containerPort: 8775
              protocol: TCP
          env:
            - name: LIGHTSTACK_JWT_SECRET
              valueFrom:
                secretKeyRef:
                  name: lightstack-secrets
                  key: jwt-secret
            - name: DB_PASSWORD
              valueFrom:
                secretKeyRef:
                  name: lightstack-secrets
                  key: db-password
            - name: LIGHTSTACK_DB_URL
              value: "postgres://lightstack:$(DB_PASSWORD)@postgres.lightstack.svc.cluster.local:5432/lightstack?sslmode=disable"
          volumeMounts:
            - name: config
              mountPath: /app/config/lightstack.yaml
              subPath: lightstack.yaml
            - name: storage
              mountPath: /var/lib/lightstack   # = state_path (default); change both together
          livenessProbe:
            httpGet:
              path: /livez
              port: keystone
            initialDelaySeconds: 30
            periodSeconds: 15
            timeoutSeconds: 5
            failureThreshold: 3
          readinessProbe:
            httpGet:
              path: /readyz
              port: keystone
            initialDelaySeconds: 10
            periodSeconds: 10
            timeoutSeconds: 5
            failureThreshold: 3
          resources:
            requests:
              cpu: "250m"
              memory: "256Mi"
            limits:
              cpu: "2"
              memory: "1Gi"
      volumes:
        - name: config
          secret:
            secretName: lightstack-config
        - name: storage
          persistentVolumeClaim:
            claimName: lightstack-storage
```

### Service

```yaml
apiVersion: v1
kind: Service
metadata:
  name: lightstack
  namespace: lightstack
  labels:
    app: lightstack
spec:
  type: ClusterIP
  selector:
    app: lightstack
  ports:
    - name: keystone
      port: 35357
      targetPort: keystone
      protocol: TCP
    - name: nova
      port: 8774
      targetPort: nova
      protocol: TCP
    - name: neutron
      port: 9696
      targetPort: neutron
      protocol: TCP
    - name: cinder
      port: 8776
      targetPort: cinder
      protocol: TCP
    - name: glance
      port: 9292
      targetPort: glance
      protocol: TCP
    - name: placement
      port: 8778
      targetPort: placement
      protocol: TCP
    - name: metadata
      port: 8775
      targetPort: metadata
      protocol: TCP
```

### PodDisruptionBudget

Ensures at least one replica stays available during rolling updates or node drains:

```yaml
apiVersion: policy/v1
kind: PodDisruptionBudget
metadata:
  name: lightstack-pdb
  namespace: lightstack
spec:
  minAvailable: 1
  selector:
    matchLabels:
      app: lightstack
```

---

## Health Checks

Use the health endpoints on the Keystone listener (port 35357):

- **Liveness**: `GET /livez` checks that the process is up without calling dependencies.
- **Readiness**: `GET /readyz` checks database reachability, bound listeners and the
  dependencies required by the selected mode; failures return 503 and remove the pod
  from load balancing. A database outage does not trigger a liveness restart.

`GET /v3` is version discovery and does not prove that dependencies are ready. The
Helm chart also uses `/readyz` for its startup probe to allow initial setup to finish.

---

## Ingress Configuration

Lightstack uses non-standard ports. Two approaches work in practice.

### Option A: Path-based routing (single hostname)

Route all OpenStack API traffic through a single hostname using path prefixes:

```yaml
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: lightstack
  namespace: lightstack
  annotations:
    nginx.ingress.kubernetes.io/rewrite-target: /$2
    nginx.ingress.kubernetes.io/use-regex: "true"
spec:
  ingressClassName: nginx
  rules:
    - host: openstack.example.com
      http:
        paths:
          - path: /identity(/|$)(.*)
            pathType: ImplementationSpecific
            backend:
              service:
                name: lightstack
                port:
                  name: keystone
          - path: /compute(/|$)(.*)
            pathType: ImplementationSpecific
            backend:
              service:
                name: lightstack
                port:
                  name: nova
          - path: /network(/|$)(.*)
            pathType: ImplementationSpecific
            backend:
              service:
                name: lightstack
                port:
                  name: neutron
          - path: /volume(/|$)(.*)
            pathType: ImplementationSpecific
            backend:
              service:
                name: lightstack
                port:
                  name: cinder
          - path: /image(/|$)(.*)
            pathType: ImplementationSpecific
            backend:
              service:
                name: lightstack
                port:
                  name: glance
```

### TLS and the advertised catalog scheme

The Keystone service catalog advertises one URL per service, **including its port**
(e.g. `https://<host>:9292`). To make those URLs `https`, set the `LIGHTSTACK_ENDPOINT_SCHEME=https`
environment variable (default `http`) alongside `LIGHTSTACK_ENDPOINT_HOST`; this rewrites the
scheme of every catalog endpoint and resource self-link at presentation time.

Because the advertised URLs keep their per-service ports, TLS must be terminated
**per service port** — use **Option B (port-based)** below with TLS on each port (one
host/wildcard certificate covers them all). A single-`:443` path-based ingress (Option A)
is *not* compatible with `LIGHTSTACK_ENDPOINT_SCHEME=https`, since the catalog would still point
clients at `https://<host>:<service-port>` rather than `https://<host>/<service-path>`.

### Option B: Port-based routing (separate LoadBalancer services)

The simpler approach when you can allocate multiple external IPs or use a cloud load balancer:

```yaml
apiVersion: v1
kind: Service
metadata:
  name: lightstack-keystone-lb
  namespace: lightstack
spec:
  type: LoadBalancer
  selector:
    app: lightstack
  ports:
    - port: 35357
      targetPort: keystone
---
apiVersion: v1
kind: Service
metadata:
  name: lightstack-nova-lb
  namespace: lightstack
spec:
  type: LoadBalancer
  selector:
    app: lightstack
  ports:
    - port: 8774
      targetPort: nova
```

Repeat for each service. This matches the port layout used in the Docker Compose deployment and requires no path rewriting.

---

## Scaling

For API scaling, persist the database and any local backing files, and configure the multi-node networking/storage requirements in the [chart](../charts/lightstack/README.md). Increasing `replicas` alone does not provide those guarantees:

```bash
# Only after replacing local backing and configuring a multi-node topology:
kubectl scale deployment lightstack -n lightstack --replicas=3
```

### HorizontalPodAutoscaler

This example is for a separately configured shared-backend API deployment. Do not apply
it to the one-pod local-storage manifest above.

```yaml
apiVersion: autoscaling/v2
kind: HorizontalPodAutoscaler
metadata:
  name: lightstack-hpa
  namespace: lightstack
spec:
  scaleTargetRef:
    apiVersion: apps/v1
    kind: Deployment
    name: lightstack
  minReplicas: 2
  maxReplicas: 10
  metrics:
    - type: Resource
      resource:
        name: cpu
        target:
          type: Utilization
          averageUtilization: 70
    - type: Resource
      resource:
        name: memory
        target:
          type: Utilization
          averageUtilization: 80
```

### Connection pooling

With multiple replicas each holding up to 50 database connections, connection count grows linearly. Use [PgBouncer](https://www.pgbouncer.org/) in transaction mode between Lightstack pods and PostgreSQL to cap actual backend connections:

```yaml
# Add to your deployment environment:
- name: LIGHTSTACK_DB_URL
  value: "postgres://lightstack:$(DB_PASSWORD)@pgbouncer.lightstack.svc.cluster.local:5432/lightstack?sslmode=disable"
```

---

## Monitoring

Lightstack exposes **no `/metrics` endpoint and no Prometheus listener as of v0.6.x** — the platform-level health surface today is the per-service health endpoints the liveness and readiness probes use (see [OPERATIONS.md "Monitoring"](OPERATIONS.md)). Prometheus integration is planned; the scrape annotations and `ServiceMonitor` below are the shape a future deployment will take, kept here so the rollout is a config flip rather than a redesign. Until an `/metrics` endpoint ships, a scraping Prometheus receives nothing.

Operational signals available today:

| Signal | Alert threshold | Notes |
|--------|----------------|-------|
| Pod restarts | > 2 in 5 min | Points to crash loop — check liveness probe |
| Readiness probe failures | Any sustained | Pod receiving traffic but not responding |
| PostgreSQL connection errors | Any | Database availability problem |
| HTTP 5xx rate (via your ingress) | > 1% of requests | Application errors |
| Request latency p99 (via your ingress) | > 2s | Performance degradation |

Once metrics exist, a Prometheus Operator `ServiceMonitor` would look like:

```yaml
apiVersion: monitoring.coreos.com/v1
kind: ServiceMonitor
metadata:
  name: lightstack
  namespace: lightstack
spec:
  selector:
    matchLabels:
      app: lightstack
  endpoints:
    - port: keystone
      path: /metrics
      interval: 30s
```

---

## Helm Chart

The chart is **available now** at [`charts/lightstack`](../charts/lightstack/README.md)
(not `deployments/helm/` — ignore older references). It renders the configmap from a
real `values.yaml` schema (`values.schema.json`, `additionalProperties: false`), so
only the documented keys are accepted:

```yaml
image:
  repository: ghcr.io/your-org/lightstack   # REQUIRED — no default
  tag: "<tag>"

replicaCount: 2

database:
  url: "postgres://user:pass@host:5432/lightstack?sslmode=disable"  # REQUIRED

secrets:
  jwtSecret: ""      # REQUIRED — no insecure default
  adminPassword: ""  # REQUIRED — no deployment runs with admin/secret

nova:
  libvirtMode: stub          # stub | real
neutron:
  networkingMode: stub       # stub | iptables | ebpf
cinder:
  storageMode: local         # stub | local | rbd | local,rbd
glance:
  storageMode: local         # stub | local | rbd | s3 | local,rbd | local,s3 (rbd ops unimplemented)
```

```bash
helm install lightstack ./charts/lightstack -f my-values.yaml
```

Full key reference, probes, drain handling and the host-state teardown jobs:
[charts/lightstack/README.md](../charts/lightstack/README.md). The manifests in this
guide remain useful for understanding what the chart renders.

---

## SQLite backend (single node)

Instead of an external PostgreSQL, a single-node deployment can keep all state in one SQLite file on the node, through the Helm chart. PostgreSQL stays the default; SQLite is opt-in and selected only by the `database.url` scheme.

```yaml
# values.yaml (excerpt)
database:
  url: sqlite:///var/lib/lightstack/db/lightstack.db   # absolute path under realMode.hostStoragePath
nodeSelector:
  kubernetes.io/hostname: <your-node>                  # SQLite requires a node pin
```

```bash
helm install ls charts/lightstack \
  --set image.repository='REPLACE_REGISTRY/lightstack' \
  --set secrets.jwtSecret='REPLACE_JWT' --set secrets.adminPassword='REPLACE_PASSWORD' \
  --set database.url='sqlite:///var/lib/lightstack/db/lightstack.db' \
  --set nodeSelector."kubernetes\.io/hostname"='REPLACE_NODE_NAME'
```

What the chart does for a SQLite URL:

- **Node-local hostPath, no PVC.** The database directory (`<realMode.hostStoragePath>/db`, holding `lightstack.db` and its `-wal`/`-shm` files) is mounted as a `hostPath` with `type: DirectoryOrCreate`. In real mode it lives inside the existing `host-storage` mount; in stub mode the chart adds a hostPath scoped to the db directory only. The database shares the node's disk and is **lost with the node** — accepted, as the VM disks in real mode already are.
- **`strategy: Recreate`** in both stub and real mode, so the old pod releases the file before the new one opens it (a brief API outage on upgrade — no two writers).
- **`LIGHTSTACK_DB_BACKEND=sqlite`** on every container that runs the binary, so a `sqlite://` URL hidden in a Secret is refused at startup.

Render-time guards (the install fails fast, naming the problem) — SQLite is refused when:

- the path is not under `realMode.hostStoragePath`;
- there is no node pin (`nodeSelector` or `affinity.nodeAffinity`) — a rescheduled pod would start a fresh database on another node;
- `deploymentMode` is not `single-node`, or `replicaCount > 1`;
- it is combined with `database.existingSecret` or `secrets.existingSecret` (SQLite is selected only through `database.url`).

**Filesystem requirement:** SQLite needs working POSIX file locks, so `realMode.hostStoragePath` **must be a local filesystem — not NFS or CephFS**, whose locking can corrupt the database.

**Uninstall and retention** (`dataRetentionPolicy`): the teardown purge Job is pinned to the same node as the workload, reads the database to enumerate the release's VMs, and — under `delete` — removes the node-local trees with the `db/` directory **last**. Under `retain` (the default) nothing runs and `db/` stays on the node; a reinstall on the same node opens the database and resumes. The three db files (`lightstack.db`, `-wal`, `-shm`) belong together and are never moved individually — to copy the database, take a backup ([below](#backup-integrity-check-and-restore)).

> **Note:** A namespace enforcing the `baseline` or `restricted` Pod Security level rejects the pod — SQLite (like real mode) requires a hostPath volume.

### Backup, integrity check and restore

These procedures are for **real-mode** SQLite deployments (`realMode.enabled: true`). A stub-mode release mounts only the `db/` directory, so the backups directory is not on the node and stub mode is not backed up. PostgreSQL deployments use `pg_dump`; `backup` and `check` refuse a PostgreSQL URL and say so.

The examples use release `ls`, `realMode.hostStoragePath` `/var/lib/lightstack` and the chart's config path `/app/config/lightstack.yaml`. Flags go before the file name.

#### Take a backup

`lightstack-migrate backup` copies the database while Lightstack keeps serving requests — a consistent copy taken inside the database, never a copy of the live file, which can catch it mid-write:

```bash
kubectl exec deploy/ls-lightstack -- /app/lightstack-migrate backup -config /app/config/lightstack.yaml
# ✅ Backup written to /var/lib/lightstack/backups/lightstack-20261028T143000Z.db
```

- The backup is **one file**, with no `-wal` or `-shm` beside it, named after its UTC time.
- It is `0600` in a `0750` directory, like the database: it holds the same data, password hashes included.
- It **never overwrites**: an existing target is refused. Pass a name to choose one: `backup -config … /var/lib/lightstack/backups/before-upgrade.db`.
- `<hostStoragePath>/backups` sits beside `db/`, not inside it, so `dataRetentionPolicy: delete` leaves it on the node. It is still **lost with the node** — copy backups off it:

```bash
POD=$(kubectl get pod -l app.kubernetes.io/name=lightstack,app.kubernetes.io/instance=ls -o jsonpath='{.items[0].metadata.name}')
kubectl cp "$POD":/var/lib/lightstack/backups/lightstack-20261028T143000Z.db ./lightstack-20261028T143000Z.db
```

Backups accumulate until you delete them; nothing prunes or schedules them.

#### Check integrity

```bash
kubectl exec deploy/ls-lightstack -- /app/lightstack-migrate check -config /app/config/lightstack.yaml
# ✅ Integrity check passed (schema version <N>)
```

`check` only reads, so it runs against the serving database with no downtime. On a damaged database it exits non-zero and lists the problems SQLite found. It also refuses a file that holds no Lightstack schema — an empty file passes SQLite's own check, and restoring one would start Lightstack as a fresh install — and one missing any table, index or column its schema version requires, which it lists: Lightstack would start on such a file and fail later. `check` reads the image's migrations to know that schema, so it also refuses a database written by a newer Lightstack. A database an interrupted migration left marked dirty is refused too, since Lightstack will not start on it; the message says how to repair it.

#### Restore

Restoring replaces the database with a backup. **Delete `lightstack.db-wal` and `lightstack.db-shm` first.** Left in place, SQLite replays the old write-ahead log onto the restored file at the next open, and the "restored" database comes back holding the data written after the backup.

The running container has no shell, and a Deployment scaled to zero leaves no pod with the node's storage mounted, so the file work happens in a node debug pod:

```bash
# 1. Stop Lightstack. Wait until the pod is gone: nothing may hold the database.
kubectl scale deployment ls-lightstack --replicas=0
kubectl wait --for=delete pod -l app.kubernetes.io/name=lightstack,app.kubernetes.io/instance=ls --timeout=120s

# 2. A debug pod on the node, from the Lightstack image. The node's filesystem is under /host.
#    Give the command (sh): without one the image would run its own entrypoint.
kubectl debug node/<node> -it --image=<registry>/lightstack:<tag> -- sh
```

In the debug pod (copy a backup kept off the node in first with `kubectl cp ./backup.db <debug-pod>:/host/var/lib/lightstack/backups/`):

```sh
H=/host/var/lib/lightstack                       # /host + realMode.hostStoragePath
rm -f $H/db/lightstack.db-wal $H/db/lightstack.db-shm
cp $H/backups/lightstack-20261028T143000Z.db $H/db/lightstack.db
chmod 600 $H/db/lightstack.db
LIGHTSTACK_DB_URL=sqlite://$H/db/lightstack.db /app/lightstack-migrate check -config /app/config/lightstack.yaml
exit
```

```bash
# 3. Remove the debug pod (kubectl debug names it node-debugger-<node>-<suffix>), then start Lightstack.
kubectl delete pod 'REPLACE_NODE_DEBUGGER_POD'
kubectl scale deployment ls-lightstack --replicas=1
```

Lightstack migrates a backup taken by an older version forward when it starts. A backup taken by a **newer** version is refused — the pod fails with `the database is at migration version N, but this Lightstack knows versions up to M` — run that version, or restore a backup this one wrote.

#### Recovery

If the database is damaged, restore the latest backup that passes `check`. Data written after that backup is lost.

If no usable backup exists, salvage what SQLite can read with the `sqlite3` shell's `.recover` command. The Lightstack image ships no `sqlite3`, so this runs off the node: stop Lightstack as in step 1, and copy `lightstack.db` together with its `-wal` and `-shm` — the three are one database — into one directory on a machine with Docker or Podman. Run `.recover` there with Alpine's `sqlite3`: distribution builds such as Debian's and Ubuntu's lack the `sqlite_dbpage` table it needs and stop with `no such table: sqlite_dbpage`, leaving an empty file.

```bash
podman run --rm -v "$PWD":/w docker.io/library/alpine:3.24 sh -c 'umask 077 && apk add -q sqlite && sqlite3 /w/lightstack.db ".recover" | sqlite3 /w/recovered.db && chown "$(stat -c %u:%g /w/lightstack.db)" /w/recovered.db'
```

(`docker run` takes the same arguments.) `.recover` is best effort. Restore `recovered.db` with the procedure above: its `check` refuses a result that holds no Lightstack schema, or only part of it, and lists what is missing.

---

## Production Considerations

### PostgreSQL

Use an external, highly available PostgreSQL instance. Options:

- **Patroni** (self-managed HA)
- **Cloud-managed**: AWS RDS, Google Cloud SQL, Azure Database for PostgreSQL
- **In-cluster operators**: CloudNativePG, Zalando Postgres Operator

Minimum version: PostgreSQL 19.

### Secrets management

Do not put the JWT secret or database password in a ConfigMap. Options beyond native Kubernetes Secrets:

- **External Secrets Operator** with AWS Secrets Manager, GCP Secret Manager, or Vault
- **Sealed Secrets** (Bitnami) for GitOps workflows
- **Vault Agent Injector** for direct pod injection

### Storage

For `cinder.storage_mode: local` or `glance.storage_mode: local`:
- Use a PVC backed by a block storage class, not `emptyDir`
- `ReadWriteOnce` confines writable mounts to one node; coordinate replicas and use shared backends for multiple nodes: Glance `s3` (e.g. Ceph RGW; Glance `rbd` is an unimplemented placeholder) and Cinder `rbd` (Cinder has no `s3` mode)

For `rbd` mode, provide Ceph credentials and `ceph.conf` via a separate Secret and mount them at `/etc/ceph/`.

For `s3` mode, set `glance.s3_bucket`, `glance.s3_region`, and optionally `glance.s3_endpoint` (for MinIO or Ceph RGW).

### Networking mode

`neutron.networking_mode: iptables` requires the pod to run privileged with access to host network namespaces. Only use this on Linux worker nodes with the appropriate node-level permissions. For most Kubernetes deployments, `stub` mode is the right choice unless Lightstack is managing actual VM networking on bare-metal nodes.

### JWT secret rotation

The JWT secret is stateless — all tokens signed with the old secret become invalid immediately when the secret changes. There is exactly one active secret (no dual-secret grace mechanism), so rotation requires a maintenance window: clients re-authenticate after the change.

### CORS

Set `server.cors_allowed_origins` to your actual Horizon hostname(s). The default `localhost` entries are for development only and will cause browser-side API failures in production.

### Resource sizing

Starting points based on observed usage:

| Workload | CPU request | Memory request | Replicas |
|----------|-------------|----------------|---------|
| Development | 100m | 128Mi | 1 |
| Small production | 250m | 256Mi | 2 |
| Medium production | 500m | 512Mi | 3–5 |
| Large production | 1000m | 1Gi | 5+ with HPA |

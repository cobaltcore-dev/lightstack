# Remaining Work and Validation

**Updated**: December 21, 2026
**Version**: Unreleased (post-v0.6.1)

Lightstack serves the two newest stable OpenStack releases, selected by `api_version`:
`actual` is 2026.2 Hibiscus and `previous` is 2026.1 Gazpacho. The historical
[Flamingo blueprint](blueprint.md) estimates ~335 functional operations under its counting
rule; that number is not a compatibility percentage for either current release.

## Implemented and Continuously Validated

- **Core APIs:** Keystone, Nova, Neutron, Cinder and Glance, plus a Placement stub and
  EC2-compatible metadata. Gophercloud contract tests and CLI conformance check the
  selected release; coverage of a workflow does not imply coverage of every API operation.
- **Real-mode single node:** libvirt/KVM guests, per-instance qcow2 disks, networking,
  cloud-init metadata and block storage. Run the Linux host checks before relying on a
  particular host/backend combination ([real-mode runbooks](REAL_MODE_TESTING.md)).
- **Networking:** per-network bridges, optional VXLAN, a network node holding router/DHCP
  namespaces, and security groups enforced by per-port iptables chains (SPEC-033).
- **Storage:** Cinder local/RBD; Glance local/S3. Native Ceph RBD requires a Ceph-enabled
  build and cluster configuration. Real mode does not fall back to stub on dependency failure
  ([storage modes](STORAGE_MODES.md)).
- **Identity revocation:** shared database events invalidate revoked tokens across nodes.
  Hibiscus supports cascade and per-user revocation; Gazpacho supports individual-token
  revocation ([Identity behavior](KEYSTONE_AUTH_FLOW.md#token-revocation)).
- **Database:** PostgreSQL 19 or single-node SQLite, baseline plus one migration per
  release. The migration squash requires a fresh installation; an older database cannot
  be upgraded in place ([upgrade guide](UPGRADING.md)).
- **Terraform:** the unmodified provider's compat scenario covers compute, networks,
  security groups and volumes. The separate sc007 runbook checks a deeper real-mode
  topology. Terraform Swift object storage is outside those scenarios
  ([harness and runbooks](../test/terraform/README.md)).

## Remaining Limitations

| Area | Current limit | Reference |
|---|---|---|
| Rate limiting | The config block and ADR exist, but no rate-limiting middleware reads it | [ADR-002](adr/ADR-002-rate-limiting-architecture.md), [configuration](CONFIGURATION.md#rate-limiting-configuration) |
| Placement | Stub version discovery and empty resource listings; full allocation/scheduling remains work | [implementation](../internal/placement/placement.go) |
| eBPF | The eBPF filter is not wired; ebpf mode enforces per-port iptables rules | [eBPF status](EBPF_STATUS.md) |
| Glance RBD | Accepted configuration values have placeholder RBD operations; use S3 for shared images | [storage modes](STORAGE_MODES.md) |
| Live migration | Moving running guests between hypervisors needs orchestration beyond the API-level operations | [real-mode limitations](REAL_MODE_TESTING.md#known-limitations-current-implementation) |
| Horizon | The bundled image is Flamingo 2025.2; the compatibility report records its tested UI scope and outstanding host/browser passes | [Horizon report](compatibility/HORIZON_COMPATIBILITY_REPORT.md) |
| Monitoring | No Prometheus listener or `/metrics` endpoint ships | [operations](OPERATIONS.md#monitoring) |
| Release packaging | The server still lacks the release version interface; builds and deployment images require explicit operator validation | [Makefile](../Makefile), [installation](INSTALLATION.md) |
| Bootstrap secrets | The binary warns on its default JWT secret and permits admin/secret; configure real credentials before exposing services | [quickstart credentials](QUICKSTART.md#default-credentials) |

Federation/SAML, Heat, Barbican, Designate and Octavia remain separate feature work. Their
absence is not evidence that every existing core-service operation is complete.

## Validation Before Deployment

1. Choose the API release, database and per-service operating modes explicitly.
2. Run the contract and CLI conformance gates against that configuration; fixtures must
   use the same disposable database as the test server.
3. For real mode, run the Linux host checks for networking, storage, metadata and console
   access. Stub results do not prove guest behavior.
4. Configure passwords/JWT secrets, TLS termination, state paths and database backups.
   Review [operations](OPERATIONS.md) before running destructive teardown or migrations.

## Historical Reports

[STATUS.md](../STATUS.md) and [ROADMAP.md](../ROADMAP.md) preserve earlier project snapshots.
The [October review](review/comprehensive-review-report-2026-10-12.md) records findings at
`e909227`; its release verdict is historical. Refer to current code, the spec covering
an area, CI and mode-specific validation evidence when deciding whether work remains.

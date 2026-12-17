# Upgrading Lightstack

One section per release, newest first. Each says what to do when upgrading to that release from
the one before it. A fresh install needs none of it.

## v0.7.0

### The migration squash

v0.7.0 restarts the database migrations. The migrations of earlier releases are replaced by one
baseline, `001`, for each backend. From v0.7.0 on, a release adds at most one migration, named
after the release (`002_v0.8.0`).

Nothing is upgraded in place. A database migrated by an earlier Lightstack is refused, untouched,
at start, by `lightstack-migrate up`, `down`, `goto` and `force`, and, on SQLite, by `check`:

```text
the database is at migration version 59, from before the migration squash. Recreate the database. See docs/UPGRADING.md, "The migration squash"
```

`lightstack-migrate status` prints `Status: PRE-SQUASH` with the same message and exits 1.

So install v0.7.0 on an empty database. Nothing in the old one carries over; back it up first only
if you may go back to the earlier release (`pg_dump` on PostgreSQL, `lightstack-migrate backup` on
SQLite).

In real mode, first remove what the earlier install created on each node: its guests, their
networks and its node-local storage. Do it while the old database still exists, because the
teardown reads it to find them. Run the earlier build's `cleanup` command with its configuration
(`lightstack cleanup -config …`), or uninstall its Helm release with `dataRetentionPolicy: delete`.

With Lightstack stopped, empty the database:

- **PostgreSQL**: drop the database and create it again, empty and with the same owner.
- **SQLite**: move the database file away, together with its `-wal` and `-shm` files. v0.7.0
  creates it at its first start.
- **Docker Compose** (`deployments/docker-compose.yml`): `docker compose -f deployments/docker-compose.yml down -v`
  removes the database volume.
- **The shared development and test database**: `make db-down && make db-up`.

Then start v0.7.0: `up -d` with Compose, or `helm upgrade` to the v0.7.0 chart and image on
Kubernetes. On bare metal, the checkout at `/opt/lightstack` that `scripts/deploy-single-node.sh`
creates, run as root:

```bash
cp /opt/lightstack/config/lightstack.yaml /root/lightstack.yaml.keep
git -C /opt/lightstack fetch origin --tags
git -C /opt/lightstack checkout -f v0.7.0
cp /root/lightstack.yaml.keep /opt/lightstack/config/lightstack.yaml
make -C /opt/lightstack build
systemctl start lightstack.service
```

The deploy script writes the node's configuration over the tracked `config/lightstack.yaml`, so
the copy keeps it across the forced checkout.

> **Never run an earlier Lightstack on a v0.7.0 database.** The old build reads the restarted
> numbering as its own. On PostgreSQL it applies its migrations from `002` over the baseline,
> inserts the default security group's two egress rules a second time and stops, dirty, at `003`.
> Going back to an earlier release therefore means recreating the database, or restoring a backup
> taken before the upgrade. The old build predates every check, so nothing stops it.

### PostgreSQL 19

Lightstack is built and tested against PostgreSQL 19, which is now the minimum. CI, the Compose
files and `make db-up` run `postgres:19.0-alpine`, and `scripts/deploy-single-node.sh` installs
`postgresql-19`.

PostgreSQL does not open a data directory of an earlier major version. A Compose volume a
PostgreSQL 18 image initialised stops the `postgres` container at start, and Lightstack waits for
it:

```text
there appears to be PostgreSQL data in:
  /var/lib/postgresql/18/docker
```

The migration squash recreates the database anyway: `docker compose -f deployments/docker-compose.yml down -v`
removes the old volume, and `make db-down && make db-up` replaces the development database. An
external PostgreSQL server of an earlier version is upgraded with PostgreSQL's own tools
(`pg_upgrade`) before v0.7.0 is installed on it.

### Security-group membership reaches the ports

A server's security groups now live on its ports, the list the firewall is built from. Adding or
removing a group through the compute API changes the ports, and with them what reaches the server.
It used to change a separate record that the firewall never read, so a group added to a running
server opened nothing and a group removed closed nothing.

| | before | after |
|---|---|---|
| `addSecurityGroup` / `removeSecurityGroup` | changed a record of the server's; the ports and the firewall stayed as they were | change every port of the server, and its chains on its node, before the answer |
| the group in either action | by name only | by name or by id, as server create, resolved in the server's project |
| either action on a server with no port | `202` | `404`, "instance_id `<id>` could not be found as device id on any ports", as upstream |
| removing a server's last group | `400 cannot remove last security group from instance` | `202`, as upstream: its ports carry no group and admit replies only |
| a server's `security_groups` | its own record, with `default` invented when it held none | its ports' groups, one entry per port and group; no key when they carry none |
| an interface attached with `net_id` | a port with no group | a port in the project's `default` group, created if missing; the server's other groups are not copied, as upstream |
| `PUT /v2.0/ports/{id}` with `security_groups` | ignored, or `400 no updates provided` when it was the only field | replaces the port's groups and converges its chains before the answer |
| `POST /v2.0/ports` with `security_groups: []` or `null` | the port got `default` | the port gets no group; absent still gives `default` |
| `GET /v2.0/security-groups?id=…&name=…` | every group of the project | the groups matching `id` (repeatable) and `name` |
| deleting a group a port carries | `204`, and the group left every port | `409 SecurityGroupInUse`, as upstream |
| deleting a group that does not exist or is another project's | `204` | `404` |
| deleting a port or a server whose port has a floating IP | the floating IP kept its fixed IP, router and `ACTIVE`, and its NAT stayed | the floating IP loses its port, fixed IP and router and goes `DOWN` in the same step, and the network node stops forwarding it before the answer |
| the `forceDelete` server action | deleted the instance row and its domain; the server's ports and volume attachments stayed | deletes the server as `DELETE` does: its boot ports go, ports attached by id are detached, its volumes are released |
| any real-mode change — a port's groups, a rule, a floating IP, a router, a network, a subnet, a port, a port forwarding — that the node holding its state cannot apply, or that waits more than one second | answered success | `500`, and the change is undone; a deletion keeps its record |
| a server's `security_groups` naming a group of another project that an administrator put on its port by id | named to the tenant | named only to an administrator, as upstream, which skips a group its caller cannot list |
| a server deletion whose boot port is a port forwarding's internal port | the forwarding went, its floating IP kept its router and `ACTIVE` | the floating IP is freed with it, as a port's deletion frees it: no router, `DOWN` |
| a deletion that loses a race with another deletion of the same server | `404`, and the tenant's detached port was bound back to its old node | `404`; the port stays as the winning deletion left it |

#### The Networking API

| | before | after |
|---|---|---|
| `GET /v2.0/security-groups` with `description`, `project_id`, `tenant_id`, `stateful`, `revision_number`, `shared` or the tag filters | ignored: every group of the project | honoured, as upstream; an administrator's `project_id` names any project; a boolean filter that is not one answers `400` |
| a group's representation | no `stateful`, `revision_number`, `shared` or `tags` | all four: `stateful` as created, `revision_number` from `0`, one more on every update and on every rule added or deleted; `shared: false`, `tags: []` |
| creating a group with `"stateful": false` | ignored | a stateless group: its ports' traffic is not connection-tracked. A port carrying stateful and stateless groups at once answers `409 SecurityGroupConflict`, and changing `stateful` on a group a port carries `409 SecurityGroupInUse` |
| `PUT` or `DELETE` of a group with `If-Match: revision_number=<n>` | ignored | `412 RevisionNumberConstraintFailed` when the revision differs; `400 Bad if-match request` for two `revision_number=` tags or a number that does not parse. Other entity tags, `*` among them, are still ignored |
| a new group's rules | none | two egress rules, IPv4 and IPv6, as upstream |
| creating a rule upstream refuses: a `direction`, `ethertype` or `protocol` it does not know; ports without a protocol, on one without ports, or out of range; a `remote_ip_prefix` that is no address or network, or of the other family; a remote prefix and a remote group together | `201`, stored as sent | `400` under upstream's name (`SecurityGroupRuleInvalidProtocol`, `InvalidCIDR`, `SecurityGroupRuleParameterConflict`, `SecurityGroupProtocolRequiredWithPorts`, …), storing nothing |
| a rule whose `security_group_id` is not a UUID | `404` | `400`, as upstream |
| a boolean query filter — a group listing's `shared` and `stateful`, a network listing's `shared` and `router:external`, a subnet listing's `enable_dhcp`, Cinder's `?usage=` | ignored by the group listing; the network and subnet listings and Cinder took Go's `strconv.ParseBool` words (`1`/`0`, `t`/`f`, `true`/`false`, some capitalisations) and ignored any other | upstream's words, in any case: `yes`/`no`, `y`/`n` and `on`/`off` too |
| a rule's `remote_ip_prefix`, `protocol`, `ethertype` and ports | stored as sent | stored as upstream stores them: an address as its host prefix (`192.0.2.10` → `192.0.2.10/32`), a netmask as a prefix length, a protocol name lowercased and `any` as none, an IPv6 rule's `icmp` as `ipv6-icmp`, ports `1`–`65535` as none, `ipv4` as `IPv4` |
| a `default` group created from now on, and the seeded project's | egress only | egress, and ingress from its own members, IPv4 and IPv6; still nothing open to every address |
| listing groups or rules, or creating a group, in a project that has no `default` yet (no port so far) | no `default` listed | the project's `default` is created first, as upstream: `?name=default` finds it |
| `GET /v2.0/security-group-rules` with `security_group_id`, `direction`, `protocol` and the other attribute filters | ignored: every rule you can see, for an administrator every project's | honoured, each repeatable: `openstack security group rule list <group>` lists that group's rules |
| deleting an unused `default` as a non-administrator | `204` | `409 SecurityGroupCannotRemoveDefault` |
| renaming `default` | `200` | `409 SecurityGroupCannotUpdateDefault`; its description still changes |
| creating a group named `default` (any case), or renaming one to it | `500` for `default` exactly, which the unique name refused a second time; another case, `Default` say, accepted | `409 SecurityGroupDefaultAlreadyExists` |
| a group name used twice in a project | `500` | `201`: names repeat, as upstream |
| a name several of your groups share, in server create, `addSecurityGroup` or `removeSecurityGroup` | — | `409 NoUniqueMatch`; `GET /v2.0/security-groups/{name}` answers `404`, list with `?name=` instead |
| floating-IP creates sent at the same time | could answer `500` | each `201`, with an address of its own |
| a floating IP on a port no router joins to its network, a port on a subnet without a gateway included | create `201`, update `400` | `404 ExternalGatewayForFloatingIPNotFound`, storing nothing |
| a second floating IP of one external network on a fixed IP | accepted | `409 FloatingIPPortAlreadyAssociated` |
| a floating IP on a network with no IPv4 subnet | an address of `192.0.2.0/24` | `400` |
| a floating IP's address | from `.100` up in the network's first subnet | the lowest free address of the pools of the network's IPv4 subnets; `400 ExternalIpAddressExhausted` when they are taken |
| a floating IP's `fixed_ip_address` that is not the port's; a taken `floating_ip_address` | accepted | `400`; `409 IpAddressAlreadyAllocated`. `subnet_id` and `floating_ip_address` are honoured |
| a floating IP's `floating_ip_address` chosen by a caller holding neither `admin` nor `manager` (`openstack floating ip create --floating-ip-address`) | honoured | `403 PolicyNotAuthorized`, as upstream: the address is an administrator's or the project manager's to choose. Lightstack seeds no `manager` role; create it and assign it on a project to give its holders the choice |
| a subnet's `allocation_pools` | ignored on create and update; reported as computed | stored, validated as upstream (`400 InvalidAllocationPool`, `400 OutOfBoundsAllocationPool`, `409 OverlappingAllocationPools`, `409 GatewayConflictWithAllocationPools`) and reported. Ports, DHCP ports, router gateways and floating IPs take their addresses from them. An external network's floating range is set through its pools |
| a subnet's `dns_nameservers` on create | stored as sent | each an IP address of the subnet's IP version, an IPv4 one without leading zeros, none twice, at most 5, as upstream; `400` otherwise, storing nothing. An update still ignores them |
| a requested fixed IP that is its subnet's network or broadcast address | a port ignored any requested address; an interface attach took it | `400 InvalidIpForSubnet`, on a port and an interface attach |
| `POST /v2.0/ports` with `fixed_ips` | ignored | honoured, as upstream |
| deleting a subnet a port or a floating IP has an address on | `204`, the port or floating IP keeping a dangling address | `409 SubnetInUse`; the network's DHCP port does not count |
| a router interface on a subnet the router already has, or on one without a gateway | `500` | `400`, storing nothing |
| a router interface on another project's subnet, a shared network's included, as a non-administrator; on the subnet of the router's gateway; or on a subnet overlapping one of its interfaces' | `200` | `400`, as upstream, storing nothing |
| a port, a router gateway's `external_fixed_ips` or a floating IP requesting its subnet's gateway address, held by nothing | ignored: none of the three allocated a requested address | allocated, as upstream's IPAM does; `409 IpAddressAlreadyAllocated` once something holds it. The pools still leave the gateway out |
| a router interface on a subnet whose gateway address a port holds, another router's interface say | `200`, two ports holding one address | `409 IpAddressAlreadyAllocated` |
| changing the `gateway_ip` of a subnet a router's gateway is on | the routers kept the previous default route | every such router's default route moves before the answer; when one cannot take it, `500` and the update is undone |
| a router's gateway | `external_gateway_info` as the request gave it; no address allocated | a port with `device_owner` `network:router_gateway` holding an address from the pools, or the one requested, reported in `external_gateway_info.external_fixed_ips`; requesting one is administrator-only (`403`), as upstream |
| `enable_snat` in a router's `external_gateway_info`, from a non-administrator, on create or update (`openstack router create`/`set` with `--enable-snat` or `--disable-snat`) | stored and applied, `false` sending the router's subnets out un-NATed | `403 PolicyNotAuthorized`, whatever the value, as upstream: an administrator's to set. A gateway without it masquerades, as before |
| a port forwarding on a floating IP no port uses | `400` ("floating IP must be associated with a router") | `201`, as upstream: the router is found through the internal port and recorded on the floating IP, which the last forwarding frees |
| a port forwarding on a floating IP a port uses; to an internal port with a floating IP of its own | `201` | `409 FloatingIPPortAlreadyAssociated`; `409 PortHasBindingFloatingIP`, as upstream. Free the floating IP first: `openstack floating ip unset --port` |
| giving a floating IP its port forwardings use a port | accepted | `409 FipInUseByPortForwarding`, as upstream |
| removing an interface, or clearing or changing a gateway, that a floating IP or one of its port forwardings goes through | accepted | `409 RouterInterfaceInUseByFloatingIP`; `409 RouterExternalGatewayInUseByFloatingIp` |
| deleting a router that a member's own port names as its device, with owner `network:router_gateway` | the member's port deleted with the router | the member's port stays: only the router's own gateway port goes |
| deleting a router's interface port with `DELETE /v2.0/ports/{id}`; an administrator deleting its gateway port | `204`, the router losing the interface and its floating IPs their path | `409 ServicePortInUse`, administrators included, as upstream. Remove them through the router: `openstack router remove subnet`, `openstack router unset --external-gateway` |
| ports | — | report `binding:host_id` to administrators; each network with DHCP has a port with `device_owner` `network:dhcp`, as upstream |
| another project's port naming a server in `device_id` | changed by the server's group actions, or vetoing them; listed in its groups; detached or deleted with it | left alone, as the server's addresses already left it: a server's ports are its project's |
| a `device_owner` starting `network:` on a port of another project's network, set by a non-administrator on create or update | stored | `403 PolicyNotAuthorized`, as upstream: only an administrator or the network's project gives a port a network's role |
| another project's ports on a shared network, for a non-administrator | listed and shown, with their addresses and servers | not visible, as upstream: a port is its project's and its network owner's to read; a marker naming one answers `404` |
| an administrator's Networking API listings | the administrator's own project's resources | every project's, narrowed by `project_id`/`tenant_id`, as upstream; a show by id reaches any project's resource |
| `project_id`/`tenant_id` in a create of a port, security group, subnet, router, floating IP, QoS policy, RBAC policy, trunk, metering label, subnet pool or address scope | ignored: the caller's project owned it | an administrator's sets the owner, as upstream; another project named by a member, the two spellings disagreeing, or a project that does not exist answer `400` |
| an administrator's update, delete or action on another project's resource by id | `404` | allowed, as upstream; a create may reference another project's resource by id. Names still resolve in your own project only |
| the message of a `409` `NetworkInUse`, `RouterInUse`, `GatewayIpInUse` or `SecurityGroupInUse` | `Cannot <operation>`, the reason in `detail` | upstream's: `Unable to complete operation on network <id>. There are one or more ports still in use on the network, id for these ports is: <ids>.`, `Router <id> has ports still attached: <ports>`, `Current gateway ip <ip> already in use by port <port>. Unable to update.`, `Security Group <id> in use.`; `detail` empty. A network's floating IPs and port-less gateways are named the same way |
| a port's create response | written from the request: no `project_id`, no `binding:host_id` for an administrator, `status` always `ACTIVE`, the timestamps the handler's | the port as its show reports it, read back after the create |
| a subnet's create and update responses | create: written from the request, with the handler's timestamps; update: no `created_at` or `updated_at` | the subnet as its show reports it, read back after the change |
| `addSecurityGroup`/`removeSecurityGroup` with a `name` of blanks only | `404` | `400`, as upstream ("Security group name cannot be empty"); a missing `name`, `400` "Security group not specified" |
| `POST /v2.0/subnets` with an IPv6 CIDR and `ip_version: 4`, or `ip_version: 5` | `201`: stored as given, an IPv6 range as an IPv4 DHCP subnet that crashed the network node's reconciliation | `400`, as upstream's `_validate_ip_version`; an absent `ip_version` is the CIDR's |
| one address requested twice in a port's `fixed_ips` or a gateway's `external_fixed_ips` | `201`/`200`, the address stored twice | `400` "Duplicate IP address"; two entries naming only a subnet get two addresses |
| a gateway update with `external_fixed_ips: []`, or naming only the subnet it has an address on | `200`, the address moved | `200`, the address kept, as upstream |
| a port forwarding's update to another internal port | checked the port's project and address only | checked as a create: `409 PortHasBindingFloatingIP`, `400` for a port the floating IP's router does not reach; a create to such a port `400` too |
| `PUT /v2.0/networks/{id}` unsetting `router:external` while a router's gateway is on it | `200` | `409 ExternalNetworkInUse`, as upstream |
| a trunk or a subport on another project's port, or a malformed subport id | `201`/`200`; the owner's own trunk on it then `500` | `404`; a malformed id `400` |
| a port update that answers `500` (its firewall change could not be applied) | its groups went back, its other fields stayed | all of it goes back, compare-and-set |
| `device_owner` changed into or out of `network:*` on a bound port | the port's chains changed at the next reconciliation pass | its node is converged before the answer, or `500` and undone |
| `POST /v2.0/ports` with a `network:*` `device_owner` | the port got `default`, or the groups given | no group, as upstream: a trusted port carries none |
| a rule with `remote_group_id: ""` | `404` (SQLite) or `500` (PostgreSQL) | `201`, no remote group, as upstream |
| the rule listing's `ethertype`, `protocol`, `remote_ip_prefix`, `port_range_min`/`_max` filters | compared as sent: `ipv4`, `TCP` or a bare address listed nothing | converted as upstream: any case, a prefix as netaddr prints it; a port that is not one `400`; `protocol=any` lists rules without one |
| a router interface on a subnet whose gateway a floating IP holds | `200`: the address held twice | `409 IpAddressAlreadyAllocated` |
| `add_router_interface` with `port_id` | `404 subnet` | adds the port as the interface, as upstream; `409 PortInUse`, `400` for no fixed IP, a second IPv4 subnet, a subnet the router has, or an IPv6 address on a network where the router has an IPv6 port already; a subnet and a port together `400`. Every fixed IP of the port is on the router's leg, and a removal by one of its subnets takes only that subnet off the port |
| an IPv6 subnet added by subnet to a router with an IPv6 interface port on its network | a second interface port | the subnet's gateway joins that port, as upstream |
| a floating IP's `fixed_ip_address` without a `port_id`; an update's non-string `fixed_ip_address` or `description` | ignored | `400`, as upstream |
| an allocation pool address with an IPv6 zone (`%eth0`) | stored and handed out | `400 InvalidAllocationPool` |
| the auto-allocated topology's network where the node coordinates VXLAN | `flat`, MTU 1500 | `vxlan`, MTU 1450, as a network create makes |
| deleting a rule while its group is deleted (PostgreSQL) | one of the two `500`, deadlocked | both complete: the rule's delete takes the group's lock first |

#### The real-mode layout: a clean break

Real mode moves to upstream's layout for a network node:

- One node, the **network node**, holds every router, each in a namespace `qrouter-<router id>`, and
  every network's DHCP and metadata, each in a namespace `qdhcp-<network id>`. Floating IPs, port
  forwardings and the routers' SNAT live in the routers' namespaces; the network node answers ARP for
  the routers' and floating addresses on its uplink, and no other node holds them. With VXLAN on,
  `neutron.network_node` (the chart's `neutron.networkNode`) names the network node and Lightstack
  refuses to start without it; without VXLAN the node is its own.
- Every port is firewalled on the node its guest runs on, both ways, as upstream's iptables driver:
  chains `ls-i`, `ls-o` and `ls-s` per port, built from its groups, remote groups resolved to their
  members' addresses. This needs the `br_netfilter` module and
  `net.bridge.bridge-nf-call-iptables` and `-ip6tables` at `1`: Lightstack sets them at start, and its
  readiness fails, naming `bridge-netfilter`, while they do not hold. The router namespaces' NAT rules
  need iptables' `comment` match (`xt_comment` with the legacy backend), the ports' chains its
  `physdev` match (`xt_physdev`).
- A guest's TAP whose port is gone — deleted while the guest runs — has its frames dropped both ways before
  any port's chains see them, those addressed to the node itself included, by two fixed chains, `ls-bound-in` and
  `ls-bound-out`, in both families; teardown removes them. Such a TAP used to reach every bound port on its bridge,
  checked only by the receiver's ingress.
- A rule with protocol `vrrp` (112) no longer fails the node's whole firewall commit: protocols are written by
  name exactly where iptables prints one, otherwise by number, and `gre`, `108`, `135` and ICMP type `255` alone
  are no longer rewritten on every pass.
- Requests waiting together on a node's firewall, a router or a network's DHCP share one convergence: many guests
  booting at once on one node no longer run out of the one-second wait and end in `ERROR`.
- The node-to-node call goes straight to the node's tunnel address, never through an `HTTP_PROXY` the
  environment names. `neutron.network_node` is read trimmed, and a node that is not the network node removes
  the routers and DHCP it holds only while the named node is active.
- `lightstack cleanup` bounds its removal of an older deployment's project namespaces at one second, a failure
  failing the purge.
- Guests reach metadata in their network's namespace, named by network and address. The host's own
  listener (`metadata.bind_address`) names no caller by its address any more; only `X-Instance-ID`, from
  loopback or with `metadata.trust_instance_header`, names an instance there.
- No bridge holds an address, no dnsmasq runs on the host, and the host carries no floating-IP NAT,
  floating addresses or filter chains of its own.

Nothing converts a host running the earlier layout: each node is reset before this release starts, as
"The migration squash" describes, and what it held is created again.

This release recognises only its own router namespaces, `qrouter-<router id>`. Once the earlier build's cleanup
has run, remove any of the earlier layout's that a node still holds, named `qrouter-` and the first 11
characters of the router's id:

```sh
ip netns list | awk '/^qrouter-/ && length($1) == 19 {print $1}' | xargs -r -n1 ip netns del
```

When it starts, this release removes once what a mark or a name makes Lightstack's of an earlier layout:
marked floating-IP NAT, the `LS-NSI-*` and `LS-SG-*` chains, bridge addresses, the per-bridge metadata DNAT,
host dnsmasq and Neutron's `tap-*` devices. It never touches an unmarked rule, which it cannot tell from an
operator's own, and no cleanup finds one whose record is gone: those of floating IPs and subnets deleted before
the upgrade stay. List them on each node with

```sh
iptables -t nat -S PREROUTING | grep -- '-j DNAT' | grep -v lightstack-fip
iptables -t nat -S OUTPUT | grep -- '-j DNAT' | grep -v lightstack-fip
iptables -t nat -S POSTROUTING | grep -- '-j MASQUERADE'
```

and remove the ones that are not yours.

Floating addresses must reach the network node's uplink: on a LAN the node's ARP answers do it; where
an underlay delivers only the addresses assigned to a node, allow the floating range for the network
node there.

#### Kubernetes and Compose

- `realMode.privileged` is gone: real mode always runs the pod, and the purge Job, privileged, since Kubernetes
  allows the bidirectional `/run/netns` mount to privileged containers only. Remove the key from your values;
  the schema refuses it (`additional properties 'privileged' not allowed`).
  The pod, and the teardown purge Job, mount the host's `/run/netns` with bidirectional propagation,
  so the routers' and networks' DHCP namespaces are the host's and outlive the pod. The pod also mounts
  `/lib/modules` read-only for `modprobe br_netfilter`; the purge Job does not.
- A multi-node release with `multiNode.vxlanEnabled: false` no longer renders: without VXLAN every node was its
  own network node and every change touching another node answered `500`. The chart's `neutron.networkNode`
  and VXLAN checks are skipped under `secrets.existingSecret`, whose configuration the chart never renders. On
  PostgreSQL, real mode no longer creates an empty `<hostStoragePath>/db`; on SQLite it creates the directory
  `database.url` names.
- The turnkey Compose (`scripts/deploy-turnkey.sh`) mounts the host's `/run/netns` and `/lib/modules` as the
  KVM file does, and creates `/run/netns` first: its routers' and networks' DHCP namespaces outlive the
  container.
- The KVM Compose file mounts `/run/netns:/run/netns:rshared` and `/lib/modules:/lib/modules:ro`. The
  host's `/run` must be a shared mount, as systemd makes it. Podman, unlike Docker, does not create a
  missing bind source: create `/run/netns` on the host first.
- Multi-node: name the network node. In the chart, `neutron.networkNode`, its Kubernetes node name;
  with VXLAN on, the chart refuses to render without it. In Lightstack's own configuration,
  `neutron.network_node`, its `LIGHTSTACK_NODE_NAME`, else its host name.

### The service catalog is no longer cached

With `cache.enabled: true`, Keystone kept each project's service catalog, as served to callers
addressing `LIGHTSTACK_ENDPOINT_HOST` (`localhost` when unset), in Redis for 24 hours, already
resolved, and nothing ever removed it. So for up to a day:

- a service or endpoint created or deleted, or a service changed, through the Identity API
  reached no token's catalog, although `openstack endpoint list` showed it;
- a restart with a different `LIGHTSTACK_ENDPOINT_SCHEME` (for example `tls.enabled` in the chart)
  or `glance.s3_endpoint` kept handing out the old URLs;
- a release whose migrations add or fix catalog rows shipped without clients seeing them.

The catalog is now read from the database on every token issue and validation. Every change above
shows in the next token, on every node. The cache still serves flavors, images and networks, so
`cache.enabled` keeps its meaning for them. This only matters where caching is enabled; it is off by
default in both `config/lightstack.yaml` and the chart.

Entries the previous version wrote (`service_catalog:<project>:<host>`) are never read again and
expire within 24 hours. There is no action to take. To drop them at once:

```bash
redis-cli --scan --pattern 'lightstack:service_catalog:*' | xargs -r redis-cli del
```

Adjust the prefix if `cache.key_prefix` is not the default.

The bundled compose stacks (`deployments/docker-compose.yml`, `deployments/docker-compose-sqlite.yml`)
no longer start a Redis or set `LIGHTSTACK_REDIS_URL` / `LIGHTSTACK_CACHE_ENABLED`. The binary never
read either variable, so those stacks never ran with the cache on. To use the cache, set `cache:` in
the configuration file.

### The usage reports follow upstream

`GET /v2.1/os-simple-tenant-usage` and `GET /v2.1/os-simple-tenant-usage/{project}` (Horizon's
Overview, `openstack usage list` and `openstack usage show`) now answer as Nova does:

- **Paging, from microversion 2.40.** `limit` (at most 1000) and `marker` are honoured, instances
  come in project-then-id order, and a full page carries `tenant_usage_links` /
  `tenant_usages_links`. Before, every request returned every instance, so Horizon's Overview paged
  forever once a project had an instance. Below 2.40 a report lists at most 1000 instances.
- **The window.** `start` and `end` are honoured. A report lists the instances launched before
  `end` and not terminated before `start`, deleted ones included. An instance that never launched is
  not listed. Without `start` and `end` the window is the time of the request.
- **The figures.** `hours` is the time inside the window. `total_vcpus_usage`,
  `total_memory_mb_usage` and `total_local_gb_usage` are vCPU-, MB- and GB-**hours**, no longer plain
  sums. `flavor` is the flavor's name, `started_at` the launch time, `ended_at` the termination time
  and `state` the lower-case VM state (`active`, `stopped`, …, `terminated`).
- **Shapes.** One project's report with nothing in the window answers `{"tenant_usage": {}}`.
  The every-project report lists each project's instances only with `detailed=1`.
- **Refusals (`400`).** A window that is not in upstream's formats (`2026-12-08T10:00:00`,
  optionally with up to six fractional digits, or `2026-12-08 10:00:00.0`), so also any value with
  `Z` or an offset; `start` not before `end`; a negative or non-numeric `limit`; a marker naming no
  instance; and, from 2.75, any query parameter the report does not know.

Deleted instances are kept for the reports in a new table, `deleted_instances`, written when an
instance is deleted and removed with the action records after `nova.instance_action_retention`
(90 days by default). Instances deleted before the upgrade left nothing behind: they are missing
from reports of windows that include them, and their ids are unknown markers.

On PostgreSQL, launch times are now written in UTC. A launch time written earlier on a host whose
zone is not UTC is off by that zone's offset. Containers run in UTC, so the chart and the compose
stacks are not affected.

There is no setting to keep the old figures. A script that read the totals as plain sums of vCPUs,
memory and disk has to divide by hours, or read the instances' `vcpus`, `memory_mb` and `local_gb`.

### Deleting a project keeps its resources

Deleting a project (`openstack project delete`, Identity → Projects in Horizon, `DELETE /v3/projects/{id}`)
now removes the project, its role assignments and its credentials, and nothing else, as Keystone does
upstream. Before, the database's cascade also removed the records of the project's servers, server
groups, networks, subnets, ports, routers, floating IPs, port forwardings, security groups, subnet pools,
address scopes, volumes, snapshots, volume groups and quotas, and cleared its images' owner:
- in real mode the guests, their network plumbing and their disks kept running or stayed on disk,
  with nothing left that knew them;
- their usage vanished from the reports;
- other projects lost their ports on any network the deleted project owned.

Now those resources stay, still carrying the deleted project's id. An administrator lists them like
any project's (`openstack server list --all-projects`, `openstack server group list --all-projects`,
`openstack network list`, `openstack volume list --all-projects`,
`openstack volume snapshot list --all-projects`, `openstack volume group list --all-projects`), finds the
ones whose project no longer exists by comparing with `openstack project list`, and deletes them by id
through their service, which tears down what they run and records what they used. The project's
compute quotas go with `DELETE /v2.1/os-quota-sets/<project id>`; `openstack quota delete` looks the
project up first, so it cannot name a deleted one, as against upstream. Delete a project's servers,
volumes and networks first if they should go with it.

A token scoped to a project stops working once the project is deleted or disabled: every service
answers `401`, as upstream's. Before, it kept working until it expired, and could create resources in a
project that no longer existed.

Going back to the previous release is refused while such a resource exists: the down migration cannot
point a resource at a project that no longer exists. `lightstack-migrate down` then fails naming the
reference, changes nothing, and leaves the database marked dirty at version 1. To roll back:
1. run `lightstack-migrate force 2` to mark the database clean again, since its schema is unchanged;
2. delete the resources of deleted projects;
3. run `lightstack-migrate down` again.

### OpenStack release: `api_version`

Lightstack no longer targets OpenStack Flamingo (2025.2). It serves the two newest stable releases,
and the new top-level setting `api_version` chooses which:

| `api_version` | OpenStack release |
|---|---|
| `actual` (default) | 2026.2 Hibiscus |
| `previous` | 2026.1 Gazpacho |

- **Nothing to do for the default.** A configuration without the setting serves `actual`.
- **To serve the previous release**, set `api_version: previous`, or `LIGHTSTACK_API_VERSION=previous`
  in the environment, or the chart value `apiVersion: previous`. The chart passes `apiVersion` to its
  pods as `LIGHTSTACK_API_VERSION`, so under `secrets.existingSecret` it overrides your file's
  `api_version`; it refuses `LIGHTSTACK_API_VERSION` in `extraEnv`.
- **An unknown value stops startup**: `api_version "<value>" is not valid; accepted values: actual,
  previous`. Check a configuration that already carries the key for a misspelling.
- **Switching needs no migration.** The database is the same for both values; change the setting and
  restart. Every node of a multi-node deployment uses the same value.
- **One visible change:** Block Storage's root version document (`GET :8776/`) now advertises maximum
  `3.71`, as its `/v3` document already did. Before, it said `3.70`. Every other version document is
  unchanged in this release; each service's values for Hibiscus and Gazpacho arrive with that
  service's own changes.

### Identity: `GET /v3/application_credentials/{id}` is gone

No OpenStack release has this path; Lightstack did. It now answers `404` under both `api_version`
values. Read an application credential where upstream serves it:
`GET /v3/users/{user_id}/application_credentials/{id}`. The OpenStack CLI, gophercloud, Terraform and
Horizon already use that form.

### Identity: revoking a token ends what was derived from it (`actual`)

Under `api_version: actual` (Hibiscus), `DELETE /v3/auth/tokens` (`openstack token revoke`) revokes
the token **and every token obtained from it** with the `token` method — rescoped tokens, directly
or in a chain. To revoke the one token only, as before, send `?cascade=false`. Under `previous`
nothing changes.

Also under `actual`, `DELETE /v3/users/{user_id}/tokens` ends every session of a user: the user
themselves or an administrator may call it. It is the only way to end every session at once; a
password change still revokes nothing.

Every token body now carries `audit_ids` (`[own]`, or `[own, root]`), the `/v3/s3tokens` and
`/v3/ec2tokens` answers included, under both values. Clients ignore what they do not read.

On a multi-node deployment, chain and user revocations compare each token's issue instant with the
revocation's, each read from its own node's clock, as upstream does. Keep the nodes' clocks
synchronised (NTP). Revoking a single token does not depend on clocks.

### Identity: a credential update takes `blob` only

`PATCH /v3/credentials/{id}` accepts `{"credential": {"blob": "…"}}` and nothing else, under both
values, as Gazpacho and Hibiscus do. A body that also names `type`, `user_id`, `project_id` or any
other key is refused with `400` naming them — before, Lightstack updated the blob and silently
dropped the rest. The body is checked before authorization, so an invalid body answers `400` even to
a caller who may not update the credential.

`openstack credential set` sends `type` with the blob (python-openstackclient 10.4.0 requires
`--user`, `--type` and `--data`) and is therefore refused, `('type' was unexpected)`, as against
upstream. To change a credential's secret, send the `PATCH` with `blob` alone; to change anything
else, delete the credential and create it again.

### Image: the release's version list, and the paths upstream serves

`GET /` and `GET /v2` now present the selected release: under `actual` (Hibiscus) 19 versions with
`v2.18` CURRENT, under `previous` (Gazpacho) 18 with `v2.17` CURRENT — upstream's lists for an image
cache and multiple stores. Before, both answered a single `v2.9`.

Seven Lightstack-only paths, which no OpenStack release serves, move to upstream's under both
values; the old ones answer as upstream's router does (`404`, or `405` with `Allow`):

| Old path | New path |
|---|---|
| `GET /v2/cache/images` | `GET /v2/cache` |
| `DELETE /v2/cache/images` | `DELETE /v2/cache` (`x-image-cache-clear-target`: `cache`, `queue` or empty) |
| `PUT /v2/cache/images/{id}` | `PUT /v2/cache/{id}` (the image must be active; `400` otherwise) |
| `DELETE /v2/cache/images/{id}` | `DELETE /v2/cache/{id}` |
| `GET /v2/stores` | `GET /v2/info/stores` (`"default": "true"`, a string, on the first store) |
| `GET /v2/stores/info` | `GET /v2/info/stores/detail` (administrators and the `service` role) |
| `GET /v2/images/{id}/import` | `GET /v2/info/import` |

`GET /v2/cache` answers upstream's body: `cached_images` with `image_id`, `hits`, `last_accessed` and
`last_modified` in **epoch seconds** (numbers; they were date strings), `size`, and `queued_images`.
`openstack cached image list`, `queue`, `delete` and `clear` now work. `POST /v2/images/{id}/stage`
answers `405`; stage with `PUT`, as every client does.

Under `actual` only: `POST /v2/cache/clean` (uncache images no longer active), `POST /v2/cache/prune`
(uncache the oldest while the cache exceeds 10 GiB), `GET /v2/cache/nodes/{id}` (`409`: the cache has
no nodes behind it), `?prefer=<store>,…` on `GET /v2/images/{id}/file`, and `400` "Client
disconnected during chunked upload." for an upload its client cuts short.

### Image: a `web-download` import fetches its source

`POST /v2/images/{id}/import` with `web-download` used to mark the image `active` without fetching
anything. It now fetches the URI and stores what it reads, under both values, held to upstream's
import filter: `http` or `https` on port 80 or 443, no loopback or link-local destination, no IP in
an encoded form, every redirect checked by the same rules, every connection made only to an address
that passed. Lightstack also refuses `0.0.0.0` and `::`, which upstream accepts and Linux connects
to the local host. At most 10 GiB is read, with or without `Content-Length`, and the stored bytes are
the bytes the source sent.

The answer, `202`, comes once the fetch has ended — the image `active`, or back in `queued` after a
failed fetch — where upstream answers at once and fetches in the background (Lightstack runs no
background workers). A long fetch keeps the request open as long as it takes; a client that stops
waiting does not cancel it, and the image still ends `active`. An `import` task's
`import_from` is held to the same rules, with upstream's `400` messages.

### Image: `POST /v2/images/{id}/import` checks the request as upstream does

An import used to make any image `active` for any method name other than `web-download`, whatever its
status. It now checks the request in upstream's order, under both values, and changes nothing when it
refuses. A missing `method` or `name` answers `400`, and so does a method other than `glance-direct`
and `web-download` ("Unknown import method name '<name>'."), before the image is looked up. Then an
`active` image answers `409`; `glance-direct` needs a staged image (`PUT …/stage` first, status
`uploading`), `web-download` a `queued` one, and both a container and a disk format, each refused with
upstream's `409`. A `killed` image is never made `active` by an import.

### Image: an upload or import whose process stopped ends `killed`

An image a Lightstack process left in `saving` (upload) or `importing` (`web-download`) because the
process stopped used to stay there. Its node now sets it to `killed`, upstream's status for a failed
upload, once the process's liveness has gone stale — within two minutes, while a Lightstack process
runs on that node. Delete the image, which reclaims its partial data, and create it again. Block
Storage and Image now share one reservation owner per process (`reservation_owners`); nothing to do.

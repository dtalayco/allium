# Virtual Networks: Use Cases From Practice

**Status:** brainstorming, started 2026-12-11. A companion to
`virtual-networks.md`. Nothing here is decided, and the italic
vocabulary is the same candidate vocabulary used there.

## Purpose

`virtual-networks.md` holds ideas for how Allium represents a Virtual
Network. This note holds the other half: real deployments that the
Virtual Network concept must capture and make easier. Each one is
analyzed against the function classes in `virtual-networks.md`, to
find the core architectural features Allium should establish, and to
find where the ideas break.

Each case follows the same outline:

* **What it is.** The deployment, made specific.
* **Configuration space.** What an operator actually configures.
* **Virtual networks already present.** Where the concept already
  exists, under whatever name the mechanism gives it.
* **Functions.** The case broken into the function classes.
* **What Allium must express**, and **questions** the case raises.

Six cases are analyzed: MRC over SRv6 in an AI training fabric,
sonic-lab as it is built, the enterprise split into functional
groups, an EVPN-VXLAN underlay and overlay, a multi-tenant AI
cluster, and endpoints that move between Wi-Fi and cellular access.
Shorter candidates follow at the end.

Case 1 comes first on purpose. It is current, it runs in production
at the largest scale, and it inverts the usual picture: the fabric
holds almost no state, and the path is chosen at the edge. If
Allium's ideas help there, they are worth more than a better way to
configure L3 routing.

## Case 1: MRC Over SRv6 in an AI Training Fabric

### What it is

**MRC (Multipath Reliable Connection)** is an RDMA transport for
large AI training clusters. It extends RoCEv2's Reliable Connection
(RC) so that one connection (one queue pair) sprays its packets over
many paths at once, instead of being pinned to one path by an ECMP
hash. It was developed by AMD, Broadcom, Intel, Microsoft, NVIDIA and
OpenAI, is published as an open specification under the Open Compute
Project (OCP), and runs in production in OpenAI's and Microsoft's
largest training clusters. It borrows ideas from Ultra Ethernet
Transport. The mechanisms that matter here, from the MRC paper (see
Sources):

* Each packet carries an *Entropy Value* (EV), and the sender varies
  it from packet to packet. The EV selects the path.
* The NIC tracks each EV's health (good, skipped, denied, or assumed
  bad), from loss, ECN marks, delay, packet trimming and probes. Only
  good EVs carry traffic. A failed path is dropped from use in
  microseconds, by the NIC alone.
* A multi-port NIC divides its EVs among its ports, one per plane in
  a multi-plane fabric.
* EV sets and congestion-control settings are *profiles*, set up
  through a privileged control interface and bound to a queue pair
  when it is created.

**SRv6 makes the EV an explicit path.** The IETF draft "SRv6 for
Deterministic Path Placement in AI Backends" describes the fabric
side:

* Every switch has a micro-SID (uSID) with the uN behavior. In the
  draft's example the block is `5f00:0::/32`, and switch N owns
  `5f00:0:0N00::/48`: Leaf1 is `5f00:0:0100::/48`, Spine5 is
  `5f00:0:0500::/48`.
* The NIC writes the whole path, one uSID per switch hop, into the
  outer IPv6 destination address. GPU1 to GPU3 through Leaf1, Spine5
  and Leaf3 is `5f00:0:0100:0500:0300::`. Each switch shifts its own
  uSID off and forwards on the next: after Leaf1 the address is
  `5f00:0:0500:0300::`, after Spine5 `5f00:0:0300::`. The last leaf
  removes the outer header and delivers the inner packet.
* One address holds up to six uSIDs, enough for leaf, spine,
  super-spine, spine, leaf. No segment routing header is needed.
* The switches are provisioned statically at day 0. **No routing
  protocol runs in the fabric**: the draft disables dynamic routing,
  and the cited production fabric removed BGP.
* An orchestrator discovers the topology and the uSIDs, provisions
  the switches, and gives each NIC the topology. After that, choosing
  or changing a path needs no signaling to the fabric.

The uSID list is the *edge label stack*: the sender builds it, and
every switch on the path reads it.

### A specific example

A training fabric with two planes. Each plane is a two-tier Clos
with four leaves (`L1` to `L4`) and two spines (`S5`, `S6`). Each GPU
server's NIC has one port in each plane. Job `j42` runs on the
servers behind `L1` and `L3`.

Within one plane, the paths from a `L1` server to a `L3` server are:

| Path | Outer destination address | Links used |
|---|---|---|
| via `S5` | `5f00:0:0100:0500:0300::` | `L1`–`S5`, `S5`–`L3` |
| via `S6` | `5f00:0:0100:0600:0300::` | `L1`–`S6`, `S6`–`L3` |

With two planes, one queue pair has four disjoint paths. A real
fabric has tens of spines and thousands of paths per leaf pair.

What has to be consistent for this to work:

1. Each switch's static uSID entries, and its local Link to each
   neighbor named in a path.
2. The cabling: that `L1`'s port toward `S5` really reaches `S5`.
3. The topology each NIC was given, from which it builds uSID lists.
4. The ingress policy at each leaf: which sources may send packets
   addressed in `5f00::/32`.

Each lives in a different place, and nothing in the data path checks
one against another. A recabled port, or a switch whose SID was
renumbered, leaves the NICs building lists that no longer mean what
they think. The NICs then find out one path at a time, through loss.
The draft does not say how the NICs' view and the switches' state are
kept consistent, or what happens when they are not. That is the gap
Allium could fill.

### How it relates to Allium

**Visibility of the label stacks.** Allium holds the Intended
topology, the Discovered Links and every switch's configuration, so
it can compute the *path catalog*: for each leaf pair and plane, the
uSID lists and the Links each one uses. The UI shows, for any two
servers or any job, the paths they can use and what each one
crosses. Today this lives inside NICs and an orchestrator, where an
operator cannot see it.

**Verification before traffic finds the problem.** Each catalog path
is a trace in `model/composition.md`'s sense: start at the sending
leaf, apply each switch's SID function to the address, follow the
Link, and check that the packet is delivered to the right port. Most
of the claims are static:

| Claim | Class |
|---|---|
| Every switch has the uSID the catalog assigns it, and no other switch has it | Local, then across the fabric |
| Each hop in every path crosses a Link that exists and is up | Link contract, against Discovered State |
| Every catalog path is delivered to the named destination | Path |
| Paths given to different EVs share no Link (spray diversity) | Path or ensemble |
| No path crosses from one plane to another | Path |
| Between any two leaves, at least N disjoint paths survive any single failure | Ensemble |
| Only backend NICs can send into `5f00::/32` (the draft's security advice) | Local at each leaf, then path |

**Visibility of path health.** Every NIC knows which of its paths it
has denied. Gathered across NICs (through the host Driver, ADR-0002),
those verdicts point at Links: if every NIC that denies a path
through `S5`–`L3` is denied only there, that Link is suspect even
when its counters look clean. This is the gray failure that switch
telemetry alone misses, and a direct case of the thesis: behavior
that no single Device shows.

**Control.** Allium decides what goes in the catalog:

* *Drain.* Before maintenance on `S5`, remove its paths from the
  catalog and confirm the NICs stopped using them, instead of letting
  each NIC discover the outage through loss.
* *Allocation.* uSIDs are identifiers allocated across the fabric,
  like VNIs and VLAN IDs (Case 4). Allium owns the allocation and
  renders the static switch entries.
* *Path sets per job or tenant.* Give `j42` its own planes or
  spines, or keep two tenants on disjoint spines, by handing each
  only part of the catalog. Isolation then rests on which uSID lists
  a NIC may build, plus ingress filters, not on separate tables in
  the switches.

### Virtual networks already present

* **The backend fabric** is one network whose *carry* function is a
  source route. Its members are NIC ports.
* **A plane** is a disjoint network, stacked under the same members.
* **A job's or tenant's path set** is a network defined by
  membership plus allowed paths, rather than by a table. This is a
  shape the other cases do not have.

### Functions

| Function | Backend fabric with MRC and SRv6 |
|---|---|
| Classify | The NIC: a queue pair bound to an EV profile, each EV mapped to a path |
| Carry | The uSID list in the outer destination address |
| Separate | None in the switches: they hold only static SID entries |
| Distribute | The orchestrator, statically. No routing protocol |
| Interconnect | None inside the backend |
| Enforce | Ingress filters on who may send SRv6; which paths a NIC is given |

### What Allium must express

* A Virtual Network whose path set is part of its definition, chosen
  at the edge. Path choice is usually a Device decision; here it is
  an endpoint decision, and it is part of Treatment.
* A controller that is the *only* distributor of reachability (see
  "Route Distribution" in `virtual-networks.md`). The fabric has no
  routing protocol to fall back on.
* Claims about path diversity and disjointness, not only reachability.
* Health reported by endpoints (NIC path verdicts), correlated with
  Links.
* A recipe ("MRC over static SRv6 uSIDs") with strong platform
  requirements: uN with the NEXT-CSID flavor on every switch, and
  MRC NICs.

### Questions

* **Can the lab show it without MRC NICs?** sonic-lab already
  installs static seg6 routes on hosts (Case 2). A host can pin one
  route per path with an explicit segment list, so the lab could
  test the catalog, the claims and drain with ping and no new
  transport. Open: does the lab's SONiC image support uSID (uN,
  NEXT-CSID) with static SIDs and no BGP, and can the lab's Linux
  hosts encapsulate with a compressed list?
* Who owns the catalog: Allium, or an orchestrator that Allium
  verifies? The second fits P-21's leaning (Allium for policy and
  verification).
* How often does the catalog change, and how are NICs updated
  without disrupting running jobs?
* Is per-job path assignment useful, or does it waste the spraying
  that gives MRC its resilience?

## Case 2: sonic-lab As Built

### What it is

The lab the POC runs on ([mestery/sonic-lab](https://github.com/mestery/sonic-lab),
`tgen` on `main` at `e2c73c7`). It is a useful first case because it
is concrete and we can measure it. It also already holds more
virtualization than the POC has used: M4 ran `tgen -s 2 -l 4 -h 2`,
without the `-srv6` overlay.

### Configuration space

* **Physical.** Switches and Links from `topology.yml`, wired by the
  webmesh patch panel. Options: spine-leaf, mesh or ring; parallel
  Links (`-links`); hosts per switch (`-h`); ports per host (`-p`),
  where each extra port goes to a different switch.
* **Underlay.** eBGP unnumbered: one ASN per switch, one session per
  switch-to-switch Link over IPv6 link-local addresses, IPv4 routes
  with IPv6 next hops (RFC 5549). Each switch has a `/128` loopback,
  `fd00:0:0:<asn>::1`.
* **Host addressing.** Each host Link gets its own `/24` and `/64`
  from two pools (`10.0.0.0/8` and `fd00::/32`), listed in
  `addressing.txt` and applied by script. Hosts route both pools via
  their switch.
* **Advertisement policy.** The `HOST-SUBNETS` route-map advertises
  any connected subnet inside the pools, except `fd00::/48`, which
  holds the switch loopbacks and SRv6 locators.
* **Overlay (`-srv6`).** Every switch gets an SRv6 locator and an End
  SID. Each leaf (not the spines) gets:
  * a VRF, `Vrf100`, labelled `vni 100` in FRR;
  * `Vlan100`, a VLAN interface with no member ports, bound to
    `Vrf100` and addressed `192.168.<n>.1/24`, used as the VRF's
    anchor address;
  * a per-VRF BGP instance with a route distinguisher per switch
    (`<asn>:100`), one route target shared by all leaves
    (`65000:100`), and `sid vpn export auto`, so traffic arriving on
    the VRF's SID is decapsulated into `Vrf100` (End.DT4).

  Spines carry the VPN routes between leaves but hold no VRF. In
  addition, static seg6 kernel routes reach each remote switch's
  `2001:db8:<asn>::/64` overlay addresses. sonic-lab's CI checks
  cross-leaf pings over the overlay.

### Virtual networks already present

The lab has at least three logical networks, although nothing names
them:

1. **The infrastructure network.** Switch loopbacks, locators and
   SIDs in `fd00::/48`, carried by the underlay BGP.
2. **The host network.** Every subnet inside the two pools. Its
   membership is a *predicate*, "any connected subnet inside the
   pools", enforced by a route-map. The default fabric network in
   `virtual-networks.md` is exactly this. P-05's predicate-defined
   scope already exists here, written in FRR.
3. **The L3VPN.** `Vrf100` across all leaves, full mesh because every
   leaf imports and exports the same route target.

Networks 1 and 2 share the global routing table. Only prefix filters
keep them apart. Network 3 has its own table.

One network goes by five identifiers: the VRF name, FRR's `vni 100`,
a route distinguisher per switch, the shared route target, and VLAN
100 (used only as an L3 anchor, with no members). Allium would hold
one name and derive the rest as realization output.

### Functions

| Function | Host network | L3VPN (`Vrf100`) |
|---|---|---|
| Classify | Source address in the pools | Interface bound to `Vrf100` |
| Carry | Nothing: plain routed IP | SRv6 SID, between leaves (End.DT4) |
| Separate | Global table, filtered by prefix | The VRF's routing table |
| Distribute | eBGP, `redistribute connected` via the route-map | BGP VPNv4 with route targets |
| Interconnect | None needed | None: no route leaking to the global table |
| Enforce | None | None |

### What Allium must express

* A network whose membership is a predicate over address pools, not
  a list of ports.
* An L3 network that spans leaves with no L2 segment at all.
* Route-target policy as a **connectivity claim**. A shared target
  means full mesh. Different import and export targets would mean
  hub and spoke. The claim is the intent; the targets are the
  mechanism.
* Two networks in one routing table, kept apart only by filters.
  This is an isolation claim with no table separation, so checking
  it needs path analysis.

### Questions

* **A lab-ready isolation test.** Binding a host-facing port to
  `Vrf100` at runtime (`config interface vrf bind`) would put a host
  into the L3VPN. Is it then unreachable from the host network, as a
  VRF should make it? This is a cleaner isolation test than the VLAN
  matrix, and the lab can run it today.
* **M6 may not need VXLAN.** `doc/poc.md` names VXLAN/EVPN or a VRF
  for Virtual Networks that span leaves. sonic-lab already provides
  an SRv6 L3VPN with a VRF, verified in its CI.
* **Platform quirks are design knowledge.** The overlay works only
  with `seg6_enabled` on every interface, IPv6 forwarding on, and
  `net.vrf.strict_mode` set before zebra installs the End.DT4 route
  (sonic-lab #49). M4 learned similar lessons (paced writes; never
  `config vlan del`). See "Uniform Functions or Recipes?" in
  `virtual-networks.md`.

## Case 3: Functional Separation in an Enterprise

### What it is

The classic design gives each functional group its own VLAN and
subnet: Marketing, Engineering, HR. Routing between them happens at
a distribution layer, with ACLs on the routed interfaces. It is
simple and still common, but current designs have moved on in two
ways.

### How current practice has changed

Vendor reference designs for campus networks (Cisco's and Juniper's
validated designs; see Sources) now separate two levels:

* **Macro segmentation.** A VRF per business unit, tenant or
  regulated environment, carried over an EVPN-VXLAN fabric with an
  L3 routed underlay. Traffic between VRFs goes through a firewall,
  or through deliberate route leaking.
* **Micro segmentation.** Group tags assigned by identity, not by
  port or subnet. 802.1X or MAC authentication (MAB) places the user
  or device in a group, and RADIUS pushes the group to the switch.
  The tag travels in the packet (Cisco TrustSec's SGT, or the
  group-policy field of VXLAN-GBP, still an IETF draft:
  `draft-smith-vxlan-group-policy`). Policy is a matrix of group to
  group, enforced at the edge.

The VLAN still exists, but it is no longer what defines the group.
Group membership follows a person's identity, not where they plug in.

A current version of the example: Engineering, Marketing and HR are
VRFs. Contractors and IoT devices are groups inside them. The payroll
servers in HR are reachable only from the HR finance group. All
traffic between VRFs passes the firewall.

### Functions

| Function | Macro (VRF) | Micro (groups) |
|---|---|---|
| Classify | Port or VLAN at the access switch, from authentication | Identity, from 802.1X or MAB |
| Carry | VXLAN VNI between VTEPs | Group tag in the packet |
| Separate | VRF routing tables | None: groups share tables |
| Distribute | BGP EVPN | Policy server and RADIUS, not routing |
| Interconnect | Firewall, or route leaking | Not applicable |
| Enforce | Firewall policy | Group-to-group policy matrix |

### What Allium must express

* Two levels of network, one inside the other: groups inside VRFs.
  That is nesting, not just connection.
* Membership classified dynamically, by identity, at admission time
  rather than in configuration.
* A *connector* that is a firewall, with its own policy.
* Isolation within a single routing table (micro segmentation), which
  is the same shape as the host network and the infrastructure
  network in Case 2.
* Members named by identity, with the port as only the attachment
  point.

### Endpoints

This case is where identity separates from attachment, and it
prompted "Endpoints: Identity, Attachment and Binding" in
`virtual-networks.md`. Here the chain is concrete:

1. A laptop connects to an access port and presents a certificate
   (EAP-TLS over 802.1X).
2. The switch relays it to RADIUS, which returns the VRF
   (Engineering), a group tag (Contractor) and perhaps an ACL.
3. The laptop gets an address from DHCP. With DHCP snooping and
   source guard on, the switch binds that address to the port and MAC
   address; without them, it binds nothing.
4. The fabric learns the MAC and IP address and advertises them in
   EVPN. Group policy elsewhere keys on the address or the tag.
5. When the user leaves, the lease expires or RADIUS sends a change
   of authorization. Until every cache drops the binding, the address
   still carries the old access.

A printer that cannot do 802.1X joins by MAB, on its MAC address
alone. That is the weakest binding in the design, and in current
designs it lands in a restricted group for that reason.

### Questions

* Is campus in scope at all? `requirements.md` aims at AI and data
  center deployments. The pattern still matters there: the tenant
  persona (UC-04) and delegation (R-042) are macro segmentation, and
  per-job isolation is micro segmentation (Case 5).
* Group tags are a policy mechanism, not a forwarding one. Does
  "Virtual Network" cover them, or is a group something else that
  attaches to a Virtual Network?
* Identity-based classification needs an identity source (RADIUS, a
  directory). Allium would consume it, not own it.

## Case 4: An EVPN-VXLAN Underlay and Overlay

### What it is

A specific design on a SONiC spine-leaf fabric. It is chosen to show
how encapsulation fits.

* **Underlay.** eBGP unnumbered, as in sonic-lab. Each leaf has a
  loopback that serves as its VTEP (VXLAN tunnel endpoint) address.
* **Overlay.** One tenant VRF, `tenant-a`, with an L3 VNI of 50001.
  Two VLANs inside it: `Vlan10` (L2 VNI 10010) and `Vlan20` (L2 VNI
  10020), each stretched to whichever leaves have members.
* **Routing.** Symmetric IRB: each leaf has an anycast gateway on
  `Vlan10` and `Vlan20` (the same address and MAC everywhere). Routed
  traffic crosses the fabric in the L3 VNI and is bridged locally at
  each end.
* **Control plane.** BGP EVPN: type-2 routes for MAC and IP
  addresses, type-5 routes for prefixes.

In SONiC's CONFIG_DB this is roughly a `VXLAN_TUNNEL` (the source
VTEP), a `VXLAN_EVPN_NVO`, a `VXLAN_TUNNEL_MAP` entry for each VLAN
and VNI pair, and a `vni` field on the `VRF` entry, plus the FRR EVPN
configuration. These names come from SONiC's EVPN-VXLAN design and
must be confirmed against the lab image.

### Virtual networks already present

Three, nested:

* **Two L2 segments** (`Vlan10`, `Vlan20`), each a bridge domain
  stretched across leaves.
* **One L3 tenant network** (`tenant-a`) that contains both segments.
  The anycast gateways are a distributed *connector* between the
  segments, inside the tenant.
* **The underlay**, which carries all of it. Its members are the
  VTEPs, not the hosts.

### Functions

| Function | L2 segment (`Vlan10`) | Tenant VRF (`tenant-a`) | Underlay |
|---|---|---|---|
| Classify | Access port, or tag on a trunk | Anycast gateway's VRF binding | Loopback and fabric Links |
| Carry | L2 VNI in VXLAN, between VTEPs | L3 VNI in VXLAN, between VTEPs | Plain routed IP |
| Separate | Bridge domain | VRF routing table | Global table |
| Distribute | EVPN type-2 | EVPN type-5 (and type-2 host routes) | eBGP |
| Interconnect | Anycast gateway (IRB) | Border leaf, if any | None |

### How encapsulation fits

Encapsulation changes **where the contract lives**. With VLANs, both
ends of every trunk Link must agree on what tag 10 means. That is a
*link contract* in `model/composition.md`'s sense. With VXLAN, only
the two VTEPs must agree on what VNI 10010 means. The spines between
them see only the underlay's IP packet.

So the contract moves from a Link to a pair of tunnel endpoints,
across a path through another network. `model/composition.md` has no
such contract today. It would need a *tunnel contract*: the endpoints
agree, and the underlay must deliver between them. The overlay
network's Links are paths through the underlay network. This is the
*stack* relation in `virtual-networks.md`.

### What Allium must express

* Nesting (segments inside a tenant) and stacking (the tenant over
  the underlay), in one model.
* Tunnel contracts, checked at the endpoints and resting on an
  underlay reachability claim between VTEPs.
* Identifiers allocated across the fabric: VNIs, route
  distinguishers, route targets, VLAN IDs on each leaf. The same
  collision problem M4 recorded for its per-leaf VLAN allocator.

### Questions

* Does `docker-sonic-vs` forward VXLAN in its data plane? If not, the
  lab case for encapsulation is Case 2's SRv6 L3VPN, which does work.
* Symmetric and asymmetric IRB give the same connectivity with
  different realizations. Is the choice a recipe parameter, or does
  it surface in intent?

## Case 5: A Multi-Tenant AI Cluster

### What it is

A shared GPU cluster. Current reference designs (see Sources) use
three fabrics: a front end, a storage back end, and a GPU back end
running RoCE. Tenants are isolated on the GPU back end with a VRF and
VNI each, often as pure EVPN type-5 routing with no stretched L2.
Isolation can be by whole server, or by GPU when tenants share a
server. Some designs terminate the tenant overlay on a DPU in the
server rather than on the leaf.

### Why it matters to Allium

This is the deployment `requirements.md` aims at (UC-07), and it
combines things the other cases keep apart:

* **Treatment rides with the network.** RoCE needs a lossless class
  (PFC, ECN, DCQCN) end to end. A tenant's network is also a
  Treatment domain.
* **Members are inside hosts.** With GPU-level isolation, or overlay
  termination on the DPU, membership is decided in the server. This
  is "Networks Inside a Host" in `virtual-networks.md`, and the host
  side of ADR-0002.
* **Lifecycle follows jobs.** Tenant isolation is static, but some
  operators want isolation per job. One vendor describes moving from
  tenant-aware to job-aware isolation. A Virtual Network created and
  deleted by a scheduler is the automation persona's use case.
* **Several fabrics, one tenant.** A tenant spans the front-end,
  storage and GPU networks, with different realizations on each.
* **The GPU back end may not route at all.** Case 1 is a GPU back
  end with static SRv6 and paths chosen by the NIC. There, tenant
  isolation by VRF and VNI gives way to path sets and ingress
  filters.

### Questions

* Is a tenant one Virtual Network that spans three fabrics, or three
  Virtual Networks with a common owner?
* How do Treatment claims (lossless, latency) attach to a Virtual
  Network, and how are they verified on a lab that does not model
  queuing (`docker-sonic-vs`)?

## Case 6: Endpoints That Move Between Wi-Fi and Cellular

### What it is

A site with an enterprise Wi-Fi network and a private 5G network,
such as a factory or a hospital. A handheld device has both radios.
It roams between access points, and between Wi-Fi and 5G, and must
stay in the same network (the "clinical devices" group) with the same
policy. This case tests mobility and identity together. It is not a
proposal that Allium manage a cellular core: the 5G system is a
domain Allium does not manage, joined by an edge connector.

The 5G terms below are summarized from 3GPP's system architecture
(TS 23.501) from memory, and should be checked against it before
anything relies on them.

### Virtual networks already present

The 5G system is a Virtual Network system with its own vocabulary:

* A *PDU session* is membership: one endpoint in one data network.
* The *data network name* (DNN) and the *slice* (S-NSSAI) name the
  network, and the slice carries service level attributes.
* The *UPF* that anchors the session holds the endpoint's address.
  Handover between base stations changes the GTP-U tunnel from the
  base station to the anchor, not the address.
* The UPF's interface towards the data network (N6) is where the
  session leaves the cellular domain, often into a VRF on the
  enterprise fabric.

On the Wi-Fi side, the access point is the attachment point. The
anchor is the wireless controller, or the switch where the access
point's tunnel ends, or nothing, when traffic is bridged locally and
EVPN MAC mobility tracks the move.

### Functions

| Function | Wi-Fi side | 5G side |
|---|---|---|
| Classify | Identity, from 802.1X at association | Identity (SIM), from 5G authentication; the session's DNN and slice |
| Carry | Tunnel from access point, or VXLAN from the access switch | GTP-U from base station to UPF |
| Separate | VRF on the fabric | Per-session state in the UPF; slice resources |
| Distribute | EVPN, with MAC mobility | The 5G control plane (SMF), not routing |
| Interconnect | Fabric gateway | UPF to the enterprise VRF (N6) |
| Enforce | Group policy | The 5G policy function (PCF), then group policy past N6 |

### What Allium must express

* One member, two attachments, perhaps at once. The identity is the
  member; each attachment is a binding.
* An anchor in a domain Allium does not manage, behind an edge
  connector, with claims that cross it ("clinical devices reach the
  records servers by either access").
* The same identity proven by different credentials on each side:
  a certificate on Wi-Fi, a SIM on 5G. Both identity sources must map
  to one member. (Some designs use SIM credentials on Wi-Fi as well,
  with EAP-AKA'.)
* Service levels per network that hold across a move: interruption
  during handover, and latency after it.

### Questions

* Does the address survive a move between Wi-Fi and 5G? Usually not:
  each side assigns its own. Then the move is a new binding, and
  continuity is the endpoint's problem (an application retry, or
  multipath transport). Allium's claim would be about membership and
  policy, not the address.
* Is the edge connector to the cellular domain just a VRF hand-off,
  or does Allium need to read session state from it to check claims?
* Slices carry service level attributes in their definition (GSMA
  NG.116). Is that the model for Virtual Network SLOs?

## Other Candidates

Not yet analyzed:

* **A Kubernetes cluster network** with BGP to the host (as Calico
  does): pods as members, each node as a router, NetworkPolicy as
  claims. It tests members as POPs, and migration.
* **Containers on one server, then two.** Two containers on `host1`
  in network `red`, joined by a Linux bridge. One moves to `host3` on
  another leaf. The realization changes from a bridge to a VLAN plus
  routing, or to an overlay. The intent stays the same only if
  members are POPs rather than switch ports.
* **A "physical subnet".** Two groups of ports on the same switches,
  untagged, kept apart by ACL rules.
* **Air-gapped networks** on shared hardware, such as a regulated
  zone: the strongest negative claim, including through the
  management network.
* **External connectivity.** A border leaf peering with an ISP, or a
  data center interconnect: an edge connector to a domain Allium does
  not manage.
* **The out-of-band management network**, which Allium itself depends
  on (P-24).

## Across the Cases

| Function | Values seen |
|---|---|
| Classify | Port; VLAN tag; address pool; VRF binding; identity; process or namespace; the NIC, per packet |
| Carry | Nothing; 802.1Q tag; VXLAN VNI; SRv6 SID; uSID list (a source route); group tag |
| Separate | Bridge domain; routing table; prefix filter; policy only; nothing in the switches (path sets) |
| Distribute | Flood and learn; eBGP; BGP EVPN; BGP VPN; RADIUS and a policy server; an orchestrator, statically |
| Interconnect | IRB or anycast gateway; route leaking; firewall; border leaf |
| Enforce | ACL; firewall policy; group policy matrix |

Three relations between networks appear in every case except the
simplest: **nesting** (segments inside a tenant, groups inside a
VRF), **connection** (gateways, firewalls) and **stacking** (an
overlay over an underlay). Isolation inside a single routing table,
kept by filters alone, appears in Cases 2 and 3. That kind of
isolation is the hardest to check.

How an endpoint's identity is bound to the network, case by case:

| Case | Identity | Attachment point | Address from | Binding enforced by |
|---|---|---|---|---|
| 1. MRC over SRv6 | NIC port, and the job's EV profile | Leaf port | The orchestrator or IPAM | Leaf ingress filters on SRv6 sources |
| 2. sonic-lab | None: the address is the identity | Leaf port | Script, from `addressing.txt` | Nothing |
| 3. Enterprise | Certificate or MAC address | Access port | DHCP | Snooping and source guard, if on |
| 4. EVPN-VXLAN | Port or VLAN | Leaf (VTEP) | Host configuration or DHCP | EVPN learning; MAC mobility |
| 5. AI cluster | Tenant or job, from a scheduler | Leaf port, or a DPU | IPAM | Leaf or DPU configuration |
| 6. Wi-Fi and 5G | Certificate, or SIM | Access point, or base station | DHCP, or the 5G SMF | Snooping on Wi-Fi; the session on 5G |

Only Cases 3 and 6 have an identity separate from the port or the
address. In the data center cases the port is the identity, and the
binding rests on cabling and configuration being right. That is
where Allium's checks already apply. Case 2 binds nothing: any host
can use any address in the pools.

## Sources

MRC and SRv6 (Case 1):

* Sohan et al. (AMD, Broadcom, Intel, Microsoft, NVIDIA, OpenAI),
  [The Multipath Reliable Connection (MRC) Transport](https://arxiv.org/abs/2606.18170),
  arXiv 2606.18170, 2026: the transport, Entropy Values, path health,
  congestion control, and the OCP specification it describes.
* Araujo et al. (OpenAI, Microsoft), [Resilient AI Supercomputer Networking using MRC and SRv6](https://arxiv.org/abs/2605.04333),
  arXiv 2605.04333, 2026; also on [OpenAI's site](https://cdn.openai.com/pdf/resilient-ai-supercomputer-networking-using-mrc-and-srv6.pdf).
  Production experience with MRC and static SRv6. Not yet read in
  full for this note.
* Filsfils, Camarillo et al., [SRv6 for Deterministic Path Placement in AI Backends](https://datatracker.ietf.org/doc/html/draft-filsfils-srv6ops-srv6-ai-backend-04),
  draft-filsfils-srv6ops-srv6-ai-backend-04, June 2026: the uSID
  encoding, static provisioning and the orchestrator. An individual
  Internet-Draft, not a standard; later revisions exist.
* OpenAI, [MRC supercomputer networking](https://openai.com/index/mrc-supercomputer-networking),
  and AMD, [Next Gen Networking Transport for Large Scale AI Training](https://www.amd.com/en/blogs/2026/next-gen-networking-transport-for-large-scale-ai-training.html):
  announcements.
* Netdev 0x1A, [Resilient AI Supercomputer Networking using MRC and SRv6](https://netdevconf.info/0x1A/sessions/talk/resilient-ai-supercomputer-networking-using-mrc-and-srv6.html):
  the talk.
* Background: Microsoft Research's [MP-RDMA](https://www.microsoft.com/en-us/research/?p=494123)
  (NSDI 2018), earlier multipath RDMA; RFC 9800 (compressed SRv6
  SIDs, the NEXT-CSID flavor behind uSIDs).

Other cases:

* sonic-lab: `tgen/README.md` and `tgen/internal/writer/writer.go`,
  upstream `main` at `e2c73c7`.
* Cisco, [Secure Networking Cloud-Managed Campus Deployment Guide](https://www.cisco.com/c/en/us/td/docs/solutions/CVD/Campus/Cisco-Secure-Networking-Cloud-Managed-Deployment-Guide.html):
  VRF macro segmentation and TrustSec micro segmentation over
  EVPN-VXLAN.
* Juniper validated design, [campus fabric IP Clos with VXLAN-GBP microsegmentation](https://juniper.net/documentation/us/en/software/jvd/jvd-campus-fabric-ipclos-microsegmentation-vxlan-gbp/jvd-campus-fabric-ipclos-microsegmentation-vxlan-gbp.pdf).
* Juniper, [EVPN/VXLAN GPU Backend Fabric – GPU Multitenancy](https://www.juniper.net/documentation/us/en/software/jvd/jvd-ai-dc-evpn-multitenancy/evpnvxlan_gpu_backend_fabric_gpu_multitenancy.html).
* Cisco blog, [tenant-aware to job-aware isolation in shared AI clusters](https://blogs.cisco.com/datacenter/from-tenant-aware-to-job-aware-scaling-shared-ai-clusters-with-cisco-nexus-one).
* IETF, [RFC 7039: Source Address Validation Improvement (SAVI) Framework](https://www.rfc-editor.org/rfc/rfc7039),
  and [RFC 6620: FCFS SAVI](https://www.rfc-editor.org/info/rfc6620):
  binding addresses to anchors.
* IETF, [RFC 9724: State of Affairs for Randomized and Changing MAC Addresses](https://www.rfc-editor.org/info/rfc9724).
* [Blast-RADIUS](https://blastradius.fail/) (CVE-2024-3596), and
  Cloudflare's [write-up](https://blog.cloudflare.com/radius-udp-vulnerable-md5-attack).
* GSMA, [NG.116 Generic Network Slice Template](https://www.gsma.com/newsroom/wp-content/uploads//NG.116-v10.0.pdf),
  v10.0: availability, throughput and latency attributes for a slice.

The campus and AI sources are vendor documents, so they are biased
towards each vendor's own products. They are used here for the shape
of current designs, not for any product's claims.

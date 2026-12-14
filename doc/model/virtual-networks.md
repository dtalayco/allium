# Virtual Networks: Brainstorming Notes

**Status:** brainstorming, started 2026-12-10. Nothing here is
decided. Words in italics, such as *segment* and *connector*, are
candidate vocabulary, not defined terms, and the glossary gains
nothing from this note. Decisions go through `proposals.md` (P-28 and
the candidates named under "Next Steps") and then ADRs.

## Purpose

The Virtual Network is already framed as the abstraction that gives
the controller its focus (`background.md`, P-28, R-005, R-006). M4
built one: a VLAN with members and a gateway on one leaf. The VLAN
matrix then showed that the VLAN's mechanisms produce behavior no
single configuration states (`poc-notes/m4-vlan-matrix.md`).

The owner's notes of 2026-12-09 widen the question: how relevant is
the "physical network" when it is only through the definition of
abstract (virtual) networks that connectivity is determined, whether
Links have types, networks inside a server, how networks connect to
one another, and where route distribution sits. This note collects
those questions, the ideas they prompted, worked examples to test
them, and how the idea reaches across the project. The aim is to cut
the next proposals from it.

The work has two halves, kept in two notes:

* **This note: ideas for Allium.** How Allium might represent a
  Virtual Network: its parts, how endpoints are identified and bound
  to it, the function classes it is built from, how networks compose,
  and how realization works. This is the road
  to a rough schema.
* **[vn-use-cases.md](vn-use-cases.md): cases from practice.** Real
  deployments the concept must capture and make easier, each analyzed
  against the ideas here. They test the ideas, and show where they
  break.

## The Balance to Keep

Clean abstraction pulls against a practical project that people can
use. Two tests keep the balance:

* **An abstraction earns its place** when it makes a real use case
  simpler, or makes something checkable that was not. This is
  ADR-0006's schema rule ("name the consumer") applied to concepts.
* **The default experience is today's network.** Someone who runs a
  routed fabric with BGP and wants nothing more must not do more work
  than they do now. L3 is the main tool for connectivity rules, and
  Allium must not make it worse.

## Focus on Virtual Networks, not the Physical Network

In one sense there is no physical network: it is the application of
rules that determine packet forwarding (not physical connections). Of
course the absence of a physical connection may prevent forwarding,
but if this is not a fault condition, it isn't of much interest. The
task will likely be, in that case, to decompose the physical network
into disjoint ("air gapped") pieces each of which is managed
independently (by defining and managing independent virtual networks).

A Link gives *potential* adjacency, and every actual reachability is
granted by rules. `model/composition.md` already works this way: the
network is the Device functions plus the `link` map, and the only
thing passed between Devices is the packet.

The practical form of this idea is a *default fabric network*: an
explicit Virtual Network that states what the fabric does today (for
example, a BGP underlay that advertises every connected subnet). It is
not the absence of a Virtual Network. It is one with permissive
claims, written down. M4 ran into an unwritten default network: the
leaf routed `blue`'s subnet and the fabric advertised it, so every
host could reach `blue`, and nothing in `blue`'s definition said so.

## Links Are Untyped

Is a switch-to-switch Link different from a switch-to-host Link? This
note proposes that the core answers **no**. A Link joins two
Interfaces and has no type. `model/composition.md` already defines it
this way.

The differences people mean are real, but they belong elsewhere:

* **What the far Device does.** A Device whose function forwards
  between its Interfaces acts as a switch. A host that runs a routing
  protocol across several Interfaces is, in this sense, a switch. The
  role follows from behavior, not from a label on the Link.
* **What the Link promises.** Which VLANs it carries, whether Marks
  are trusted across it, whether there is a routing adjacency on it.
  These are *link contracts*, which `model/composition.md` already
  wants as first-class objects. A trust boundary is a Link whose
  contract deliberately does not honor Marks.
* **How the role is known.** A switch cannot know for certain what is
  on the far end of a port. There are three kinds of evidence:
  self-report (the LLDP system capabilities field, a BGP session),
  declaration by an operator, and inference from discovery. They can
  disagree, and disagreement is itself a drift signal.
* **The assignment of a role** is relevant in two ways: it provides
  a shorthand for the specification for configuration; it specifies
  acceptable behavior which the controller must be able to detect.

Answering "no" has a cost. Operators think in port types such as
trunk, access and routed, and the UX has to meet them there. Profiles,
as described below, are how this should be done.

## Profiles: Conventions, Not Types

Allium should not commit its core to port types, and it should
encourage users to understand that the types they use are conventions
that serve a particular approach. It should also not become a
meta-language that needs a per-project structure description before
anyone can read the resulting configuration.

A possible shape:

* A *profile* is a named, flat bundle of link-contract terms and
  defaults. `trunk`, `access` and `routed` ship as a standard library,
  visibly marked as conventions. Users can write their own.
* **The rule that keeps it from becoming a language:** a profile can
  only select terms the core already understands and give them
  values. It cannot introduce a new meaning. A new meaning is a core
  change, and under ADR-0006 that change must name the code that
  consumes it.
* No inheritance between profiles. A profile is data.
* The UI always shows what a profile expands to, so the convention
  never hides the contract.

This is in tension with R-003, which lists mechanism-specific
interface kinds (VLAN members, VLAN interfaces) in the model. If
profiles carry those distinctions, R-003 may narrow to physical
interfaces, sub-interfaces and aggregates. That is open.

## Toward a Schema: Candidate Parts

The parts a Virtual Network might have in Allium's model. The cases
in `vn-use-cases.md` test them.

* *Members.* The endpoints: Interfaces, or POPs (a process or a
  network namespace). The choice matters for migration (see "Networks
  Inside a Host"). Consumers/producers of packets. "Endpoints:
  Identity, Attachment and Binding" below argues that a member is
  better named by identity than by where it attaches.
* *Admission.* Which identities may join, with what attributes, and
  on what evidence. Intent, like claims.
* *Bindings.* Which identity is attached where, with which address,
  right now. Discovered State, never intent.
* *Segment.* L2 adjacency (for example): a broadcast domain in which
  members reach each other without a router.
* *Prefix.* An address block whose reachability comes from routing.
* *Claims.* What the Virtual Network promises, stated explicitly
  (R-006). Claims are positive ("members reach each other") or
  negative ("no path between this network and that one, including
  through the underlay").
* *Realization.* The mechanisms on each Device, chosen by the
  compiler from traits. A VLAN ID is realization output, not intent.

A Virtual Network may have a segment, a prefix, or both. Tradition
welds them together (a subnet on a VLAN), but routed fabrics that use
/31 Links and BGP to the host already have prefixes without segments.
OpenStack Neutron separates networks from subnets in the same way.

Is an L3 subnet an overlay? It can be seen as a set of namespaces
across hosts, each with an interface addressed in the prefix, plus
routing rules in the switches. This note avoids the word "overlay"
for it, because to most readers the word means encapsulation.

### Claims and what checking them needs

Claims sort into the classes of `model/composition.md`, "What Can Be
Checked Where":

| Claim | Class | Checked from |
|---|---|---|
| Membership: these ports carry this network | Local | One Device's configuration |
| Span: both ends of a trunk agree on the network | Link contract | The two Devices on the Link |
| Reachability or isolation between networks | Path or ensemble | All configuration, plus the set of paths |
| Meeting a latency or loss target | Dynamic | Telemetry |

Isolation is the claim operators most need, and the matrix showed a
VLAN does not provide it. It is also the hardest static class to
check, because it needs the set of possible paths (P-21, P-25).

### M4's `blue`, restated

A segment on `leaf1`, a prefix of `10.1.100.0/24` and two members.
The matrix measured that `blue` is reachable from every host. With
claims explicit, the preview would say so: `blue` is joined to the
default network through `leaf1`'s gateway. Today nothing states it.

## Endpoints: Identity, Attachment and Binding

`vn-use-cases.md`, Case 3, found that in current designs group
membership follows a person's identity, not the port they plug into.
That finding reaches further than campus networks, and should inform
the schema directly.

### Four things a member welds together

Traditional designs make one choice and get four things: a port is
in a VLAN, the VLAN is a subnet, the subnet is a group. Mobility,
the overlap of cellular and wired or Wi-Fi networks, and identity
based policy pull them apart:

* *Identity.* Who or what the endpoint is: a certificate, a user, a
  SIM, a workload identity, a job. It is stable across moves.
* *Authorization.* The decision that this identity may be a member
  of this network, with these attributes (a group, a Treatment), for
  this long. It can be revoked.
* *Attachment.* Where the endpoint enters the network right now: a
  switch port, a Wi-Fi access point, a cellular base station, a
  namespace on a host. It is physical, or close to it, and it
  changes.
* *Address.* How others reach it: a MAC, an IP address, a POP in the
  glossary's sense. It may or may not change when attachment does.

The glossary's POP covers the address side: "an addressable entity on
a network". Nothing in the glossary covers the identity side, and two
existing proposals use the word for other things. P-13 is about
*Device* identity and admission (switches), and P-18 is about
*operator* authorization (who may change what). Endpoint identity and
admission is a third subject, with no proposal yet.

### Attachment points and anchors

The owner's question about a VTEP fits here. A VTEP is an entry point
into a logical network, and each instance is bound to a Device. In
the terms above it is an *attachment point*: where *classify* runs,
and where identity is first bound to a network.

Mobility adds a second role, the *anchor*: the place an address is
tied to while attachment moves. When the two are separate, a move
changes the attachment and leaves the address alone.

| System | Attachment point | Anchor |
|---|---|---|
| EVPN-VXLAN fabric | Leaf (VTEP) | None: the anycast gateway is everywhere, and MAC mobility updates the attachment |
| Campus Wi-Fi with a controller | Access point | Wireless controller, or the switch where the tunnel ends |
| 5G core | Base station (gNB) | UPF (the PDU session anchor) |
| LISP | Edge router | Mapping system (identifier to locator) |
| Kubernetes | Node | None: pod addresses change on reschedule, and identity comes from labels |

The schema question is which of these Allium names. The leaning: the
attachment point is a Device function the compiler configures; the
anchor is a property of a recipe; both are visible in Discovered
State, because they are where a move shows up.

### How an identity is bound to an address

The binding is built in steps, by different systems, and each step
trusts the one before:

| Step | What happens | Examples |
|---|---|---|
| 1. Present | The endpoint offers a credential | EAP-TLS certificate, SIM, a MAC address only (MAB), workload attestation (SPIFFE), a scheduler's job record |
| 2. Authenticate | The attachment point relays it to an identity source | 802.1X with RADIUS, 5G AKA, a Kubernetes API server |
| 3. Authorize | The source returns network attributes | RADIUS attributes (VLAN, VRF, group tag, ACL), a 5G slice and data network, pod labels |
| 4. Classify | The attachment point puts the endpoint in the network | Dynamic VLAN, group tag on the port, PDU session, CNI attach |
| 5. Address | An address is assigned or claimed | DHCP, SLAAC, IPAM, the 5G SMF |
| 6. Bind | The attachment point records and enforces the pairing | DHCP snooping table with source guard, SAVI, MACsec after 802.1X |
| 7. Propagate | The binding reaches the places that enforce policy | EVPN type-2 (MAC and IP), group-tag mappings, a LISP map server, Cilium's IP-to-identity cache |
| 8. Revoke or refresh | The binding ends or moves | Lease expiry, reauthentication, RADIUS change of authorization, session release, a move |

SAVI's term for step 6 is useful: an address is bound to a *binding
anchor*, such as a port, a MAC address or a security association
(RFC 7039, RFC 7513).

The key point: **past step 6, almost nothing sees the identity.**
Devices downstream see an address, a VNI or a group tag, and act on
it. Each is a Mark in `background.md`'s sense: it stands for the
identity, and every decision downstream trusts that the binding was
correct and is still current. The Marking question ("does the
receiver read the Mark with the meaning the sender gave it?") becomes
a security question.

### Where the binding is weak

Each step has a known failure. Most are checkable from configuration
or from state, which makes them Allium's business:

* **Weak identity.** MAB trusts a MAC address, which anyone can send.
  Randomized and changing MAC addresses, now on by default in common
  client operating systems (RFC 9724), break MAB from the other side:
  a legitimate device looks new.
* **Authentication without binding.** A port is authenticated, but
  source addresses are not validated, so the endpoint can use any
  address after admission. Or a second device hides behind an
  authenticated one (a hub, or a bridging host) when the port allows
  many hosts.
* **Spoofing the address plane.** ARP and ND spoofing, rogue DHCP
  servers, rogue router advertisements, DHCP starvation. The defenses
  (DHCP snooping, dynamic ARP inspection, RA Guard, SAVI) exist but
  must be on, on every attachment point.
* **Stale bindings.** An address is reused by a new endpoint before
  every cache has dropped the old identity, so the new holder inherits
  the old one's access for a while. Mobility and short leases make this
  frequent. The exposure is the revocation latency (see below).
* **Trusting Marks from the wrong place.** VXLAN has no
  authentication: anything that can send to a VTEP's address can
  inject a packet with any VNI and any group tag. The overlay's
  isolation rests on an underlay claim: only VTEPs can reach VTEPs. A
  VLAN double tag on a trunk is the same failure at L2. This is the
  trust boundary in "Links Are Untyped", and for tunnels the tunnel
  contract has to carry it.
* **Attacks on the identity source's protocol.** RADIUS over UDP uses
  an MD5 construction that an on-path attacker can forge, turning a
  reject into an accept (Blast-RADIUS, CVE-2024-3596, 2024). The
  fixes are the Message-Authenticator attribute on every message, and
  RADIUS over TLS.
* **Hijacking a move.** EVPN treats a MAC address seen at a new leaf
  as a move. An endpoint that claims another's MAC address pulls its
  traffic, until duplicate detection stops it.
* **Failing open.** When the identity source is unreachable, many
  designs put endpoints into a fallback network so work can continue.
  That fallback is a network with real members and real reach. It
  should be a Virtual Network with explicit claims, not a hidden
  default (compare the default fabric network above).
* **The controller as a target.** If Allium holds bindings, or can
  change them, it becomes a way to grant access. That belongs with
  P-18 and NFR-004.

In terms of the claim classes in `model/composition.md`, these sort
as follows:

| Claim | Class |
|---|---|
| Every access port in this network validates source addresses | Local |
| Marks are trusted only across contracted Links and tunnels | Link or tunnel contract |
| Only VTEPs can reach VTEP addresses through the underlay | Path or ensemble |
| Bindings on the switches agree with the identity source | Dynamic: drift between two sources of state |
| A revoked identity stops forwarding within a target time | Dynamic: measured |

### Service levels for endpoints and networks

The glossary defines an SLO against a Flow Requirement, and P-15
measures per service class. Endpoints and networks need targets of
their own. Candidates:

* **Time to admit.** From link up (or association) to a reachable,
  correctly classified endpoint, broken into steps 2 to 7 above. For
  Case 5 in `vn-use-cases.md`, the same measure is time to provision
  a job's network.
* **Admission outcomes.** Success and failure rates by reason; time
  spent in a fallback network.
* **Move interruption.** Packets lost, and time unreachable, when an
  endpoint moves. Includes how fast the binding propagates: the time
  until every enforcement point has the new attachment.
* **Revocation latency.** From de-authorization to the last packet
  forwarded. The security counterpart of time to admit, and the
  measure of the stale-binding exposure.
* **Binding accuracy.** The share of bindings in forwarding state that
  match the identity source, and the age of the oldest mismatch.
* **Identity source health.** Availability and latency of RADIUS or
  its equivalent, which every admission depends on.
* **Per-network data plane.** Latency, jitter, loss, throughput and
  availability between members, as P-15 already plans per service
  class. For RoCE tenants, the lossless indicators (pause frames, ECN
  marks).

Cellular networks already attach targets to a network definition:
GSMA's Generic Network Slice Template (NG.116) lists attributes such
as availability, throughput per user and latency for a slice. It is a
precedent for a Virtual Network that carries its service level in its
definition, rather than only its Flows.

### What this means for the schema

A sketch to test, not a proposal:

* A Virtual Network's *members* are named by identity, or by a
  predicate over identities ("anything the identity source puts in
  group `hr-finance`"). Ports appear only where the identity *is* the
  port, which is still the common case in a data center fabric.
* *Admission* is intent: which identity sources are trusted, what
  evidence is enough (certificate or MAC only), and the fallback when
  the source is down.
* *Bindings* are Discovered State, read through Drivers from the
  switches (FDB, ARP and ND tables, snooping tables, EVPN routes) and
  from the identity source. Drift between the two is a first-class
  signal.
* Claims about admission and binding sit beside the reachability
  claims, and use the same classes.
* Service levels attach to the network, not only to Flows.

Allium would consume identity sources, not become one: it reads
RADIUS accounting, a scheduler, or Kubernetes, the way it reads
Devices.

## Function Classes

A small set of function classes recurs in every mechanism examined so
far (`vn-use-cases.md`, "Across the Cases"). They are candidates for
the vocabulary used to discuss how Virtual Networks are defined and
composed:

* *Classify.* Decide which network a packet belongs to as it enters:
  by port, VLAN tag, address, VRF binding, identity or process. This
  is where an identity is bound to a network, at an attachment point
  (see "Endpoints").
* *Carry.* Keep membership as the packet passes between Devices:
  nothing (a dedicated port or Link), a tag, an encapsulation header,
  or a group tag.
* *Separate.* Hold forwarding state per network on a Device: a bridge
  domain, a routing table, or only a filter.
* *Distribute.* Learn and spread reachability inside the network:
  flood and learn, a routing protocol, or the controller.
* *Interconnect.* Join networks: a gateway, route leaking, a
  firewall. These are connectors (see "Composing Networks").
* *Enforce.* Filter traffic within or between networks: ACLs, group
  policy.

Treatment (QoS, a lossless class) attaches to a network, but is not
part of defining it.

| Mechanism | Classify | Carry | Separate | Distribute |
|---|---|---|---|---|
| VLAN | Port, or tag on a trunk | 802.1Q tag | Bridge domain | Flood and learn |
| VRF-lite | Interface or sub-interface | A sub-interface per network on each Link | Routing table | A routing protocol per VRF, or static |
| EVPN-VXLAN | Port or VLAN at the leaf | VXLAN VNI, between VTEPs | Bridge domain and VRF | BGP EVPN |
| SRv6 L3VPN | Interface bound to a VRF | SRv6 SID, between edge routers | Routing table | BGP VPN with route targets |
| SRv6 source routing (MRC) | The NIC, per packet (Entropy Value) | uSID list in the outer address | None: static SID entries only | An orchestrator, statically |
| Group tags | Identity | Group tag | None: policy only | A policy server |
| ACL partition | Port | Nothing | Filters | None |
| Linux namespaces | Namespace | Nothing, inside one host | Namespace table, bridge | The kernel, or CNI |

### Carry is the composition model's question

*Carry* is the function `model/composition.md` already explains. Only
the packet passes between Devices, so if membership must survive a
hop, the packet carries it or the Link implies it. A VLAN tag, a VNI,
an SRv6 SID and a group tag are all Marks in `background.md`'s sense.
They raise the same question as DSCP: does the receiver read the Mark
with the meaning the sender gave it?

With a tag, both ends of the Link must agree: a link contract. With
encapsulation, only the tunnel's endpoints must agree, and the
Devices between them see only the outer packet. That is a *tunnel
contract*, across a path through another network, which
`model/composition.md` does not have yet (`vn-use-cases.md`, Case 4).

## Uniform Functions or Recipes?

Do the function classes translate directly into Device capabilities,
in a way that allows a uniform treatment? Or should Allium handle
each mechanism (SRv6, EVPN, VLAN) separately, and provide recipes for
configurations known to work?

**For a uniform treatment:**

* The same six functions recur in every mechanism.
* Verification needs a uniform view. A claim checker cannot be
  rewritten for each mechanism.
* One intent with several realizations (P-28's third question) needs
  a common vocabulary.

**For recipes:**

* Single functions map well onto traits ("can hold N VRFs", "can
  terminate VXLAN"). Working combinations do not. Whether a platform
  routes VXLAN, supports symmetric IRB, or needs a sysctl set before
  a route installs is knowledge about combinations.
* The POC and the lab are full of such knowledge. M4's writes land
  only when paced, and `config vlan del` must be avoided. sonic-lab's
  End.DT4 route needs `net.vrf.strict_mode` set first (sonic-lab
  #49).
* Operators trust validated designs, which is why vendors publish
  them.
* Combining functions in ways nobody has tried is the riskiest thing
  a compiler can do.

**A middle path, as a leaning for discussion: describe and verify
uniformly, realize by recipe.**

* A *recipe* is a named design known to work: "VLAN on one leaf",
  "EVPN-VXLAN with symmetric IRB", "SRv6 L3VPN". It turns intent into
  per-Device steps.
* Each recipe states which functions it realizes and how, so its
  output is checked by the same claim checker as every other recipe.
* Traits decide which recipes a Device can run. The compiler chooses
  among recipes. It does not invent new combinations.
* Recipes are to Virtual Networks what profiles are to Links:
  conventions built only from terms the core understands. The same
  rule keeps them from becoming a language.

This makes P-28's third alternative concrete (semantic Virtual
Networks, a default mechanism per scope, explicit overrides). The
core stays free of mechanisms, and mechanism knowledge still has a
home.

The leaning would be wrong if recipes multiply per platform until
each one is a one-off, so the uniform layer costs more than it
returns. It would also be wrong if claims cannot be checked over
functions alone, because the checker needs each mechanism's details
anyway.

## Networks Inside a Host

The connectivity between processes inside a server is another
network, especially with network namespaces. Bridges act as switches
and veth pairs act as Links, so the Device-function model applies one
level down. The management model Allium wants matches how these
networks are already managed.

This note leans towards exposing them, read-only first, through the
host Driver (#60, ADR-0002). The prize is migration. If membership is
defined at the POP, moving a container from one server to several
changes the realization but not the intent, and the move is
transparent to the network model (`vn-use-cases.md`, "Other
Candidates"). Case 5 there adds a second reason: with GPU-level
isolation or overlay termination on a DPU, membership is decided
inside the server.

Prior art to read first: OVN (logical switches and routers, with
logical ports bound to whichever machine hosts them), Kubernetes CNI
and NetworkPolicy, and Docker networks.

To check in the lab: whether the sonic-lab host containers have the
privileges to create and inspect network namespaces.

## Composing Networks

The use cases show three relations between networks.

**Connect.** The most familiar thing that connects networks is an L3
router. This note suggests an explicit object: a *connector* joins
two networks and carries a policy. A router is one realization of a
connector, either distributed (an anycast gateway on each leaf) or
centralized. Route leaking between VRFs, NAT, a firewall and a proxy
are others. With connectors explicit, reachability and isolation
become questions about paths in a graph of networks and connectors.
In M4, `leaf1`'s VLAN interface together with the fabric's BGP was an
implicit connector from `blue` to everything else.

**Nest.** A network inside another: L2 segments inside a tenant VRF,
groups inside a VRF (`vn-use-cases.md`, Cases 3 and 4). The inner
networks inherit the outer one's isolation and add their own.

**Stack.** A network realized over another. An overlay's Links are
paths through its underlay, and the underlay's members are tunnel
endpoints, not hosts. This is where encapsulation lives, and where
tunnel contracts rest on an underlay reachability claim. The default
fabric network is the underlay most others stack on.

### A network of networks

A recursion is worth testing. At the logical level a segment acts
like a Link and a connector acts like a Device. If the composition
model holds at both levels, Allium has one theory instead of two.

One gap shows already: `model/composition.md` defines a Link as a pair
of Interfaces, while a segment can join many. The model would need a
multi-access Link to make the recursion work.

Whether this graph forms a hierarchy is open. Nesting and stacking
are both hierarchies, but different ones: nesting divides a network,
while stacking builds one network out of another's paths.

## Route Distribution

Route distribution needs a structure that separates the routing
protocols from the tables they fill. One possible split has three
layers:

1. **Tables.** The routing and forwarding state on each Device.
2. **Distributors.** What fills the tables: connected routes, static
   routes, routes the controller injects, the fabric's BGP, and
   external peers.
3. **Policy.** Intent: what each distributor may carry, and where.

The documents already imply a self-reference: one of the controller's
jobs is route distribution. Under this split the controller is not
the top of the hierarchy. It is one distributor among several, and the
verifier of all of them. Policy is the top. This fits P-21's leaning
(protocols for base reachability, Allium for policy and
verification).

MRC over SRv6 (`vn-use-cases.md`, Case 1) is the other extreme: no
routing protocol in the fabric at all, and an orchestrator as the
only distributor. The split still holds, with one distributor, and
the verifier matters more because nothing else checks it.

Some things sit beside the controller rather than under it. External
BGP peering is an *edge connector* to a domain Allium does not manage,
whose internals are opaque. Allium's own management network (P-24) is
a network Allium depends on, and it needs protection that Allium
itself cannot override. Otherwise the controller can cut itself off.

## Effects Across the Project

| Area | What a semantic Virtual Network implies |
|---|---|
| **Model and schemas** | The Virtual Network has strong consumers (the compiler, the verifier, drift), so under ADR-0006 it earns a typed schema. Mechanism details such as VLAN IDs become realization output in the instance data, allocated by the compiler across all Devices, as M4 recommended. Profiles are data, not schema. R-003 is in tension with the untyped core. |
| **Composition and checks** | Claims map onto the composition classes (see the table above). Isolation is the most valuable claim and the hardest to check. Connectors and multi-access segments test whether the model works at the logical level. Encapsulation needs a new contract kind, the tunnel contract. |
| **Driver architecture** | Drivers realize mechanisms, not Virtual Networks. As R-025 keeps connection mechanisms out of the core, the core should not name Virtual Network mechanisms either. The compiler picks a mechanism from traits, intersected with the access envelope and management level (ADR-0006). A Driver must report enough configuration to verify each claim. The host Driver realizes namespaces, bridges and sub-interfaces. |
| **Compiler and realization** | P-28's third question becomes a compiler question: one intent, several realizations. If the recipe leaning holds, the compiler chooses among recipes rather than synthesizing, and identifiers (VLAN IDs, VNIs, route distinguishers and targets) are allocated across the fabric. M6 is the natural test. |
| **UX** | Preview gains a level above M4's per-Device steps: the change in claims ("`blue` gains a member; `blue` stays reachable from the default network"). The main view could be the graph of networks and connectors, with the physical map as a drill-down. Profiles show their expansion. Views and drift per Virtual Network (R-040, R-044) follow. |
| **Administration** | The Virtual Network is the natural unit of delegation (R-042) and of scope (P-05). P-28 depends on P-05 more than the documents say today. |
| **Endpoint identity and security** | Members named by identity need admission intent, identity sources Allium reads, and bindings as Discovered State. Binding weaknesses (no source validation, Marks trusted from anywhere, failing open) become checkable claims. Endpoint identity is distinct from P-13 (Devices) and P-18 (operators). |
| **Telemetry and SLOs** | Service levels attach to networks and to the endpoint lifecycle (time to admit, move interruption, revocation latency, binding accuracy), not only to Flows. P-15's per-class plan extends to them. |
| **Routing** | P-21's per-network option is already shaped like this. The three-layer split of route distribution refines it. |
| **Testing** | The VLAN matrix is a ready test oracle: 20 measured reachability results to score a claim checker against. |

## Existing Approaches

Read these before cutting proposals:

* **OVN:** logical switches, logical routers and port bindings that
  move between machines. The closest match to "the mechanism is a
  realization detail".
* **OpenStack Neutron:** separate network, subnet, port and router
  objects.
* **Kubernetes CNI and NetworkPolicy:** networks inside and across
  hosts; isolation stated as policy.
* **EVPN and VXLAN:** the realization for networks that span leaves.
* **Batfish:** static reachability and isolation checking from
  configuration.
* **Vendor validated designs** (Cisco CVDs, Juniper JVDs): recipes in
  practice, and the source of the current designs in
  `vn-use-cases.md`.
* **Identity and binding:** 802.1X and RADIUS; SAVI (RFC 7039 and
  its companions) for binding addresses to anchors; LISP's split of
  identifier from locator; the 5G core's PDU sessions, anchors and
  slices; SPIFFE for workload identity; Cilium for policy on identity
  rather than address.

## Open Questions

* Are members Interfaces, POPs, or both? What does each choice cost
  in discovery and in the UX?
* Can the core really leave Links untyped once trust boundaries and
  routing adjacencies must be stated somewhere?
* Where exactly is the line between a profile and a new core term?
* Do connectors and segments fit the composition model, or does the
  logical level need its own?
* Is the graph of networks a hierarchy, or a flat graph with scopes
  laid over it (P-05)?
* What is the smallest useful claim language: reachability and
  isolation only, or more from the start?
* How are external domains and the management network represented,
  and protected?
* Are the six function classes enough? Treatment is left out on
  purpose. Should it stay out?
* Is a group (Case 3's group tags) a Virtual Network, or something
  that attaches to one?
* Can claims be checked over functions alone, or does the checker
  need each mechanism's details?
* Is a member an identity, a POP, or an Interface? Can one schema
  hold all three, with the port as the degenerate identity?
* Which identity sources does Allium read in v1, if any? A data
  center fabric may have none beyond the port and the scheduler.
* Does the glossary need a defined term for endpoint identity,
  alongside POP?
* How are service levels for networks and endpoints stated, and do
  they share P-15's machinery?

## Next Steps

**Distill.**
1. Split P-28's neighbors into their own proposals, since each blocks
   different work. The numbers are only indicative:
   * P-29, Link and port roles: an untyped core with profiles, and
     R-003's tension;
   * P-30, composing networks: connect, nest and stack;
   * P-31, a hierarchy of route distribution, extending P-21;
   * P-32, networks inside a host, extending P-03;
   * P-33, endpoint identity, admission and binding, beside P-13 and
     P-18, with endpoint service levels as a question for P-15.

   The function classes and the recipe leaning feed P-28's third
   question directly.

**Extend.**

2. Carry the cases in `vn-use-cases.md` through definition,
   realization, checks and the UI, on paper, starting with Case 1
   (MRC over SRv6), then Case 2 (sonic-lab) and Case 4 (EVPN-VXLAN).
   Where the ideas strain is the finding.
3. Analyze the other candidates there, starting with containers that
   move from one server to two.
4. Write the prior-art section for Virtual Networks first (Phase 1).

**Apply.**

5. A claim-checker spike: model `leaf1`'s gateway and the fabric's
   advertisement as an explicit connector, compute reachability and
   isolation statically, and score the result against the matrix.
   This could join or replace the ECMP check as M5's first
   composition check.
6. An isolation run on sonic-lab's SRv6 L3VPN: bind a host-facing
   port to `Vrf100` and measure reachability to and from the host
   network (`vn-use-cases.md`, Case 2).
7. Namespace discovery in #60: the host Driver reads namespaces and
   veth pairs, read-only, after the lab privilege check.
   A binding check goes with it: list what binding state the SONiC
   Driver can read today (FDB, neighbor tables, EVPN routes) and
   whether `docker-sonic-vs` supports 802.1X or source validation at
   all. That decides how much of "Endpoints" the lab can test.
8. Reframe M6 as P-28's third-question test: one intent for `blue`,
   two realizations (a VLAN on one leaf, and the SRv6 L3VPN that
   sonic-lab already provides), the same claims verified both times.
9. A path-catalog spike for Case 1, with no MRC NICs: compute the
   uSID lists between leaf pairs from Discovered State, trace each
   one through the switches' SID configuration, pin one host route
   per path, and show that Allium predicts which paths a Link
   failure or a drain breaks. First check that the lab image
   supports uSIDs with static SIDs.

Steps 2, 5 and 6 are cheap and say early whether the ideas hold.
Step 9 is the most interesting to people outside the project.

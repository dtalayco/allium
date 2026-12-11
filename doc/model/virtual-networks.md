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
independently (by defining and managing indpendent virtual networks).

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

## Example Constructions of Virtual Networks

This section identifies examples of what the concept of Virtual
Network must capture and make easier. This is to help identify the
core architectural features that should be established.

* *Members.* The endpoints: Interfaces, or POPs (a process or a
  network namespace). The choice matters for migration (see "Networks
  Inside a Host"). Consumers/producers of packets.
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

## Examples

Each example should eventually be carried through four steps:
definition, realization on each Device, checks, and what the UI
shows. This note only states them.

1. **Today's fabric as the default network.** Every host-facing
   subnet is reachable from every other, through BGP. Stated as a
   network with a prefix per leaf and a claim of full reachability.
2. **M4's `blue`, with explicit claims.** A segment on `leaf1`, a
   prefix of `10.1.100.0/24` and two members. The matrix measured
   that `blue` is reachable from every host. With claims explicit,
   the preview would say so: `blue` is joined to the default network
   through `leaf1`'s gateway. Today nothing states it.
3. **A "physical subnet".** Two groups of ports on the same switches,
   untagged, kept apart by ACL rules. The realization differs from a
   VLAN; the claims (membership plus isolation) have the same shape.
4. **Two air-gapped networks.** The strongest negative claim: no path
   between them, including through the underlay and the management
   network. Only path analysis can check it. The management network
   is the usual leak.
5. **Containers on one server, then two.** Two containers on `host1`
   in network `red`, joined by a Linux bridge. One moves to `host3`
   on another leaf. The realization changes, from a bridge to a VLAN
   plus routing or to VXLAN or a VRF. The intent stays the same, but
   only if members are POPs rather than switch ports.
6. **External BGP peering.** A session to a network Allium does not
   manage. See "Route Distribution".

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
transparent to the network model (example 5).

Prior art to read first: OVN (logical switches and routers, with
logical ports bound to whichever machine hosts them), Kubernetes CNI
and NetworkPolicy, and Docker networks.

To check in the lab: whether the sonic-lab host containers have the
privileges to create and inspect network namespaces.

## Connecting Networks

The most familiar thing that connects networks is an L3 router. This
note suggests an explicit object: a *connector* joins two networks
and carries a policy. A router is one realization of a connector,
either distributed (an anycast gateway on each leaf) or centralized.
Route leaking between VRFs, NAT, a firewall and a proxy are others.

With connectors explicit, reachability and isolation become questions
about paths in a graph of networks and connectors. In M4, `leaf1`'s
VLAN interface together with the fabric's BGP was an implicit
connector from `blue` to everything else.

### A network of networks

A recursion is worth testing. At the logical level a segment acts
like a Link and a connector acts like a Device. If the composition
model holds at both levels, Allium has one theory instead of two.

One gap shows already: `model/composition.md` defines a Link as a pair
of Interfaces, while a segment can join many. The model would need a
multi-access Link to make the recursion work.

Whether this graph forms a hierarchy (a network of networks becoming
a member of a larger one) is open.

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

Some things sit beside the controller rather than under it. External
BGP peering is an *edge connector* to a domain Allium does not manage,
whose internals are opaque. Allium's own management network (P-24) is
a network Allium depends on, and it needs protection that Allium
itself cannot override. Otherwise the controller can cut itself off.

## Effects Across the Project

| Area | What a semantic Virtual Network implies |
|---|---|
| **Model and schemas** | The Virtual Network has strong consumers (the compiler, the verifier, drift), so under ADR-0006 it earns a typed schema. Mechanism details such as VLAN IDs become realization output in the instance data, allocated by the compiler across all Devices, as M4 recommended. Profiles are data, not schema. R-003 is in tension with the untyped core. |
| **Composition and checks** | Claims map onto the composition classes (see the table above). Isolation is the most valuable claim and the hardest to check. Connectors and multi-access segments test whether the model works at the logical level. |
| **Driver architecture** | Drivers realize mechanisms, not Virtual Networks. As R-025 keeps connection mechanisms out of the core, the core should not name Virtual Network mechanisms either. The compiler picks a mechanism from traits, intersected with the access envelope and management level (ADR-0006). A Driver must report enough configuration to verify each claim. The host Driver realizes namespaces, bridges and sub-interfaces. |
| **Compiler and realization** | P-28's third question becomes a compiler question: one intent, several realizations. M6 is the natural test. |
| **UX** | Preview gains a level above M4's per-Device steps: the change in claims ("`blue` gains a member; `blue` stays reachable from the default network"). The main view could be the graph of networks and connectors, with the physical map as a drill-down. Profiles show their expansion. Views and drift per Virtual Network (R-040, R-044) follow. |
| **Administration** | The Virtual Network is the natural unit of delegation (R-042) and of scope (P-05). P-28 depends on P-05 more than the documents say today. |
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

## Next Steps

**Distill.**
1. Split P-28's neighbors into their own proposals, since each blocks
   different work. The numbers are only indicative:
   * P-29, Link and port roles: an untyped core with profiles, and
     R-003's tension;
   * P-30, connecting networks: connectors;
   * P-31, a hierarchy of route distribution, extending P-21;
   * P-32, networks inside a host, extending P-03.

**Extend.**

2. Carry the six examples through definition, realization, checks and
   the UI on paper. Where the abstraction strains is the finding.
3. Write the prior-art section for Virtual Networks first (Phase 1).

**Apply.**

4. A claim-checker spike: model `leaf1`'s gateway and the fabric's
   advertisement as an explicit connector, compute reachability and
   isolation statically, and score the result against the matrix.
   This could join or replace the ECMP check as M5's first
   composition check.
5. Namespace discovery in #60: the host Driver reads namespaces and
   veth pairs, read-only, after the lab privilege check.
6. Reframe M6 as P-28's third-question test: one intent for `blue`,
   two realizations, the same claims verified both times.

Steps 2 and 4 are cheap and say early whether the abstraction holds.

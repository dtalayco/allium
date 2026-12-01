# Composition of Device Behavior

*Status: draft. Semi-formal. Treatment is deliberately left opaque
(see [plan.md](../plan.md), Phase 1, and P-07 in
[proposals.md](../proposals.md)).*

## Purpose

[background.md](../background.md) describes each Device as applying a
partial map from a packet to the Treatment of that packet, and asks
whether these partial maps, chained across Devices, produce the
intended Treatment of Flows. This document states that idea precisely
enough to answer three questions:

1. What is the shape of a Device's behavior, as Allium models it?
2. How do Device behaviors compose along a path and across a network?
3. Which properties can be checked with local information, which need
   a global view, and which can only be observed at runtime?

It does not define what a Treatment contains. Instead, each property
Allium wants to check names the small part of a Treatment it needs.
The content of Treatment is meant to grow from those needs.

## The Device Function

Each Device `d` is modeled as a function

```
T_d : (pkt, meta, state_d) → (treatment, outputs)
outputs ⊆ { (pkt', egress) }
```

where

* `pkt` is the packet as it arrives, including any Marks it carries.
* `meta` is information the Device has about the packet that is not in
  the packet itself. The most important item is the ingress Interface.
* `state_d` is the Device's state. It has two parts:
  * `config_d`: state Allium (or an operator) sets, such as
    classification rules, queue mappings, PFC settings and ECMP hash
    settings.
  * `dyn_d(t)`: state that changes on its own over time, such as
    learned tables, routes installed by a routing protocol, queue
    occupancy and pause state.
* `treatment` is what the Device does to the packet. It is **opaque**
  in this document (see below).
* `outputs` is the set of packets the Device emits and the Interfaces
  it emits them on. A packet may be modified on the way through
  (`pkt'`), for example by re-marking or encapsulation. An empty set
  means the packet was dropped. More than one element means
  replication, as in multicast.

Hosts are Devices too. A host NIC has a function of the same form,
which is how the edge enters the model (P-03).

### Why "partial"

`T_d` is partial in the sense that `config_d` may not say anything
about a given packet. The Device still does *something*, typically a
default such as best-effort forwarding or a drop. Allium should
distinguish behavior that was specified from behavior that falls
through to a default. Many problems sit in that gap.

### Treatment as opaque

A Treatment is "what a Device does to a packet." Rather than define
its contents, we assume only that a property can ask specific
questions of it. We call each such question a **projection**:

```
lossless(treatment)   → bool
queue(treatment)      → queue identifier on the egress Interface
mark_out(treatment)   → Mark written into pkt', if any
```

Each property below lists the projections it uses. The set of
projections Allium needs is, in effect, the working definition of
Treatment. It is also the minimum a Driver must be able to report
about a Device (see "Consequences" below).

## Links and the Network

A Link connects two Interfaces, normally on different Devices. Loopbacks
are allowed.
To start, we assume **every Link is bidirectional**. Each end can send
and receive, so the same Interface serves as egress for packets
leaving the Device and ingress for packets arriving. The Link is then
an unordered pair of Interfaces, and the map

```
link : (d, i) → (d', i')
```

is symmetric: if `link(d, i) = (d', i')` then `link(d', i') = (d, i)`.
A packet in a trace still crosses a Link in one direction, from the
sending Device's egress to the receiving Device's ingress.

The assumption costs little in practice. Several mechanisms Allium
cares about depend on it anyway: PFC pause frames travel *against* the
data direction on the same Link, and LLDP discovery assumes both ends
can talk. Half-duplex media, unidirectional links and circuits
(P-02) can be handled later, for example as an annotation on the Link
that restricts which directions carry traffic.

The network is the set of Device functions plus the `link` map. Note
that **the only thing passed between Devices is the packet itself**.
Anything one Device wants a later Device to know must be carried in
the packet, as a Mark, an encapsulation or a header field. Everything
else (`meta`, `state_d`) is local. This is the precise sense in which
devices act on local information only.

## Composition

### Traces

When a packet `p0` enters the network at a POP on a host, the network
produces a **trace**: the sequence of hops it takes, each recording
the Device, the packet as it arrived, and the Treatment applied:

```
(d_0, p_0, treatment_0) → (d_1, p_1, treatment_1) → ... → (d_n, p_n, treatment_n)
```

where each `(p_{k+1}, egress_k)` is an element of `outputs_k`, and
`link(d_k, egress_k)` gives `d_{k+1}` and its ingress Interface. With
replication the trace is a tree rather than a sequence. A trace ends
in delivery to a POP, in a drop, or not at all (a loop).

Two things about traces matter for everything that follows:

* At each hop, the Device classifies `p_k`, not `p_0`. If an earlier
  hop re-marked or encapsulated the packet, later hops see the
  modified packet. This is why Mark interpretation must be consistent
  (background.md, Thesis).
* The Treatment and egress at each hop may depend on `dyn_d(t)`, so
  the same packet sent at different times can produce different
  traces.

### Flow Requirements as predicates on traces

A Flow is a set of packets. A Flow Requirement can be stated as a
predicate on traces. Some examples:

* *Delivery:* every trace ends at one of the Flow's destination POPs.
* *Lossless:* every hop on every trace has `lossless(treatment)`.
* *Bounded hops:* no trace is longer than `k` hops.

A Flow's requirement is met if every trace of every packet in the Flow
satisfies the predicate. Latency and jitter fit the same form but
depend on `dyn_d(t)`, so they can rarely be decided without
measurement.

### Ensemble properties

Some important properties are not about any single trace. They
concern the whole collection of traces that the network's traffic
produces, or structures that collection creates. Examples include
whether buffer dependencies form a cycle, or whether load is spread
evenly over parallel links. We call these **ensemble properties**.
Most of the Emergent Behavior in background.md shows up as an
ensemble property.

## What Can Be Checked Where

Combining the two distinctions above (single trace vs. ensemble, and
configuration vs. runtime state) gives four classes of properties.
They differ in what information is needed to check them.

| Class | Example | Information needed | Allium's role |
|---|---|---|---|
| **Local** | Classification on `d` puts class C in a lossless queue | `config_d` of one Device | Anticipate |
| **Link contract** | `d` marks class C with DSCP 26; its neighbor maps DSCP 26 back to C | `config` of the two Devices on a Link | Anticipate |
| **Path or ensemble (static)** | No forwarding loops; no buffer-dependency cycles; no correlated hashing | `config` of all Devices, plus the set of possible paths | Anticipate |
| **Dynamic** | Incast; congestion spreading; oscillation; gray failure | `dyn_d(t)` and actual traffic | Detect, respond |

The first two rows are the most important observation in this
document. **Many end-to-end properties decompose into local checks plus
link contracts.** If every Device treats class C correctly, and every
Link preserves the meaning of the Marks that carry C across it, then
C is treated correctly end to end along any path. This is what
"consistency of state across devices" means precisely. It is also what
makes consistency checkable without simulating every packet.

Properties in the third row do not decompose this way. They need
either the set of paths packets can take, which comes from routing
(P-21, P-25), or a structure built from all of those paths together.
They can still be checked statically, before traffic flows. Static
analysis of this kind typically finds the *preconditions* for a
problem, not the problem itself. A buffer-dependency cycle makes
deadlock possible, not certain.

Properties in the fourth row can only be observed. Static analysis can
sometimes narrow where to look, but detecting them requires Telemetry.

## Example Properties

### Lossless class preserved end to end

*Projections:* `lossless`, `queue`, `mark_out`.

*Statement:* for every path that a packet of class C can take, every
hop puts it in a lossless queue, and every Link carries it with a Mark
that the next Device maps back to class C.

*Check:* decomposable.
* Local: on each Device, packets classified as C go to a queue with
  `lossless = true`, and PFC is enabled for that queue's priority.
* Link contract: on each Link, the Mark written by the upstream Device
  for C is mapped to C by the downstream Device, and PFC is enabled
  for the same priority on both ends.

The paths matter only to decide which Devices and Links are in scope.
No path-level reasoning is needed beyond that.

### No buffer-dependency cycle (PFC deadlock precondition)

*Projections:* `lossless`, `queue`.

*Statement:* build a graph whose nodes are lossless ingress buffers,
one per `(Device, ingress Interface, priority)`. Add an edge from
buffer A to buffer B if a packet held in A can be waiting for space in
B, meaning some path goes from A's Device out to the Link that ends at
B. The property holds if this graph has no cycle.

*Check:* ensemble, static. It needs the set of paths, and it must
consider every path that routing *permits*, not just the paths in use
right now. Transient states during convergence can add edges that the
steady state does not have, so a check of the steady state alone can
miss them. Techniques that avoid such cycles by construction, such as
restricting lossless traffic to up-down routing, can be expressed as
constraints the check verifies.

### No correlated hashing across tiers (ECMP polarization)

*Projections:* none from Treatment. This property is about how a
Device chooses among its `outputs`, which here is a function of the
ECMP hash configuration in `config_d`. If load-balancing policy
becomes a Treatment attribute (P-25), it becomes a projection.

*Statement:* for any two ECMP decision points that a packet can pass
through in sequence, the second choice must not be determined by the
first. A sufficient condition is that the two Devices use different
hash functions or seeds.

*Check:* ensemble, static. It is not about any single trace: one
packet's trace looks fine either way. The problem is how the whole set
of Flows is distributed across Links. The check is pairwise between
consecutive ECMP stages, but finding those pairs requires the
topology and the path set.

This is the clearest case where consistency causes the problem.
Identical configuration on every Device produces the failure.

## Consequences for Allium

* **Treatment grows from projections.** The working definition of
  Treatment is the set of projections that Allium's checks use. New
  properties add projections. This supports P-07's leaning (named
  service classes, verified rather than guaranteed) and keeps
  Treatment from becoming a taxonomy written up front.
* **A minimal Capability is "can report the projections."** For each
  property Allium checks, a Driver must be able to report enough of
  `config_d` to compute the projections that property uses. This gives
  P-22's "minimal and grown from need" leaning a concrete test: a
  Capability is needed only when a check needs it.
* **Link contracts are first-class.** Since many end-to-end
  properties reduce to local checks plus link contracts, the model
  should represent what a Link promises (which Marks mean what, and
  which priorities are lossless) as an object in its own right, not
  only as a side effect of two Devices' configuration. Trust
  boundaries (background.md, Marking) are Links where the contract is
  deliberately not honored.
* **The path set is an input.** Path and ensemble checks need the set
  of paths packets can take. That comes from routing configuration and
  state, which ties these checks to P-21 and P-25.
* **Runtime properties need correlated Telemetry.** The dynamic row
  cannot be checked from configuration. The model tells Telemetry
  *where* to look: on which Links, queues and Flow Classes.

## Open Questions

* **Nondeterminism.** Adaptive routing and packet spraying choose an
  egress based on `dyn_d(t)`, so `outputs` is not a fixed function of
  configuration. Static checks must over-approximate the possible
  egresses.
* **Time and transients.** Devices change state at different moments,
  so the network as a whole passes through states that no single
  snapshot of configuration describes. How should the model represent
  a change in progress (P-14)?
* **Representation.** Checking properties over all packets requires a
  symbolic representation of `T_d` over header fields. Header space
  analysis, Veriflow, NetKAT and Batfish are prior art here (see
  plan.md, prior-art section). As far as we know they focus on
  forwarding (reachability, loops, isolation). Treatment and ensemble
  properties are where Allium would extend them. This should be
  checked when the prior-art section is written.
* **Header field vocabulary.** Projections and classification refer to
  header fields. Which fields Allium understands is P-26.
* **Scope.** Rules (P-05) attach to Scopes. A Rule that applies
  across a Scope is, in this model, a constraint on the `config_d` of
  every Device in it, plus the link contracts between them. Whether
  that is the right way to compile Rules is a question for Phase 3.

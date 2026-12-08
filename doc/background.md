# Terminology, Context and Background for Allium

## Overview

This document accumulates background related to networking as relevant
to Allium.

Defined terms are capitalized when used in their defined sense (e.g.
"a Managed Device" vs. "a device in general").

## Thesis

Allium is driven by the following observation. Although each device
processes packets with only local information, network behavior
depends on the composition of operations across multiple
devices. First, this requires consistency of state across devices:

* Packet forwarding decisions (output port selection)
* Mapping packets to flows (including, for example, virtual network association)
* Interpreting in-stream packet marking (ECN or DSCP for example)
* Treatment semantics (e.g. what a given queue or priority means on each device)

So far, this sounds like a state synchronization problem, and that is
certainly an important part of the challenge. However, even when basic
mappings and tables are consistent, the system may be subject to
**Emergent Behavior**: effects that arise from the interaction of
independent parts of the system. We identify examples of this in the
next section.

The job of the Allium controller is first to establish and verify the
state consistency of network devices. Second, when possible it should
anticipate Emergent Behavior. When not possible, it should detect and
respond to its effects. The developers of Allium believe this can be
done by identifying the best minimal set of abstractions to model the
network, together with a way to extend that model, so that
device-specific features, new protocols and new telemetry can be
supported without changing the core abstractions.

## Emergent Behavior in Networks

Emergent Behavior is often triggered by traffic patterns, timing or
failures rather than by configuration alone, and it can appear suddenly
in a network that has been running correctly.

Some examples, grouped by mechanism:

* **Resource dependency cycles.**
  * *PFC deadlock.* Priority Flow Control pauses an upstream port when
    a buffer fills. If the buffer dependencies across several switches
    form a cycle (for example, through a transient routing loop or
    flows that bounce between tiers), every switch in the cycle can be
    waiting on another, and traffic stops permanently. No single
    switch is misconfigured.
  * *Congestion spreading and PFC storms.* Pause frames propagate
    upstream hop by hop. One slow receiver or a malfunctioning NIC
    that pauses continuously can stall flows that never traverse the
    congested port ("victim flows"), sometimes across a whole fabric.
* **Correlation.**
  * *ECMP polarization.* If switches at successive tiers use the same
    hash function and inputs, the subset of flows sent to a given
    next hop at one tier all hash to the same choice at the next.
    Some links saturate while others sit idle.
  * *Incast.* Many senders respond to one receiver at the same moment
    (common in storage and in AI collective operations), overflowing
    the last-hop buffer even though average utilization is low.
  * *Synchronized bursts in AI training.* Collective operations
    (all-reduce, all-to-all) across thousands of GPUs start in lock
    step, so the network sees a fabric-wide burst followed by
    silence. A single slow link delays the whole job, because every
    participant waits for the slowest one.
  * *Global synchronization.* Tail drop at a shared queue causes many
    TCP flows to back off and ramp up together, producing oscillating
    utilization.
* **Feedback dynamics.**
  * *Congestion control interactions.* End-to-end control loops
    (DCQCN, TCP variants) interact with switch marking thresholds
    (ECN) and with each other. Mismatched parameters, or a mix of
    algorithms, can lead to oscillation or persistent unfairness
    between flows.
  * *Routing oscillation and wedgies.* Interacting routing policies
    can fail to converge, or converge to different stable states
    depending on the order of events (BGP "wedgies", RFC 4264).
  * *Transient loops and black holes during convergence.* Devices
    update forwarding state at different times after a change, so the
    network passes through states that are not consistent even
    though the start and end states are.
* **Failure amplification.**
  * *Gray failure.* A component degrades partially (for example, an
    optic with a rising error rate, or a link dropping a small
    fraction of packets) in a way that local health checks do not
    flag but that applications feel.
  * *Metastable failure.* A transient overload triggers retries or
    rerouting that sustain the overload after the original trigger is
    gone.

These examples suggest three levels at which Allium can act:

1. **Anticipate.** Some Emergent Behavior can be predicted from the
   composed state alone. A cycle in the buffer dependency graph
   signals possible PFC deadlock. Identical hash configuration across
   tiers signals possible polarization. This is where the partial-map
   composition model (see Flows and Treatment) pays off.
2. **Detect.** Behavior that depends on traffic and timing can only
   be observed. Detecting it requires Telemetry with enough
   resolution and correlation across devices to see a network-level
   pattern rather than a set of unrelated local symptoms.
3. **Respond.** Once detected, the response may be an alert with a
   root cause, or an automated mitigation (for example, isolating a
   port that is generating a PFC storm).

## Concepts

In general, Allium assumes packet switched networks of hosts, although
circuit switching systems (e.g. optical circuit switches) should be
addressed as well. See proposals.md, P-02.

We assume a basic familiarity with networking and so do not attempt to
define things in order or avoid all circularities.

A **Packet** is a container for data. It is typically composed of headers
and data, but one device's header is another's data.

When transferred between devices, packets need **Framing** to be
delineated.

### Devices and Interfaces

Data is transferred between devices through **Interfaces**. We use the
term generically along with **Port**, but note that it is critical to
recognize that physical interfaces can be chopped up or virtualized
into sub-interfaces, by VLANs for example, or aggregated, for example
forming 802.1AX (formerly 802.3ad) link aggregates. In particular, an
Interface has a very minimal set of fixed attributes (e.g., admin
state, oper state, packet and byte counters) and a variable number of
type-specific attributes (e.g., a link aggregate has a list of
physical ports belonging to the aggregate).

**Links** connect two interfaces, usually on different devices, normally
with bidirectional packet flow.

We identify three rough classes of devices: switches, hosts and
appliances. There is gray area here, but roughly:

* Hosts run processes that produce and consume packets.
* Switches form the substrate of the network connecting hosts through multiple interfaces.
* Appliances are switches with specialized processes that may manipulate packets.

All devices have one or more physical interfaces which are connected
to other devices and through which packets are exchanged.

These classes are intentionally vague. For example, is a DPU on the
motherboard a host or a switch -- or even an appliance? At its core,
each Allium device is characterized by the interfaces it exposes and
what packet processing capabilities it has. We will strongly type
instances of devices, but not impose a strict hierarchy on those
types. The network architect or designer deploying with Allium should
be able to define these relationships to best suit their purposes.

Allium is concerned with the devices it can inspect and control, so
we define:

* **Device**: A switch, host or appliance with network interfaces for which
Allium has an operational model and which Allium can, at least,
inspect to get state and metrics.
* **Managed Device**: A Device to which Allium can send commands (as
well as inspect for state and metrics).

If needed, we'll refer to a Device which only supports inspection
(not control or configuration) as **RO** (read-only).

A standing warning once sat here as a TODO — the capability model can
become "a black hole of administrivia" that drowns the initial effort.
It is decided, and the warning stands as the reason: Drivers gain write
verbs and a connection interface they own (ADR-0003); capabilities stay
a minimal enumerated trait set grown from real Driver requirements,
with no negotiation, registry or versioning in v1 (ADR-0004); and what
Allium assumes about managed Devices is a level-2 claim recorded as a
running assumptions table (ADR-0005).

To emphasize the fact that Allium is built around a driver model for
device support, a **Driver** is the Allium component that maps between
Allium's abstractions and a specific Device's control interface.

A **Capability** is a feature or abstraction that a Driver declares a
Device supports, such as a treatment type or a telemetry
counter. Allium uses Capabilities to decide what it can ask of a
Device.

### Networks

A **Topology** is a set of Devices and the Links connecting
them. There are some templates, like spine-leaf, mesh and ring, but
Allium generally makes no assumption about the roles of positions in
these templates.

A **Network** is a physical or logical Topology. Logical networks
require some protocol for defining the virtual connectivity
(e.g. VLANs, a routing instance, an encapsulation specification).

A **Virtual Network** is a logical Network built on top of another
Network. It has its own connectivity and Rules, and may, for example,
be delegated to a Tenant for administration.

The Virtual Network is the abstraction that gives the controller its
focus. The physical network has to be represented, but most of what
Allium does on top of it is defining connectivity rules, routing
rules and treatment within a named, scoped unit — and those are best
captured by getting the Virtual Network concept right. The mechanisms
that realize one (a VLAN and a switch-virtual interface here, a
routing instance there, an encapsulation across the fabric) are the
network's equivalent of `goto`s. Each works in isolation, but the
composed behavior lives in no single configuration, and cannot be
reviewed or checked there. The POC saw this directly
(`doc/poc-notes/m4-vlan-matrix.md`). A VLAN is an L2 domain, yet a
leaf routes between its own VLAN subnets and the fabric advertises
them cross-leaf, so isolation is not a property a VLAN gives for
free. All locally correct mechanisms, composed into behavior no
mechanism documents.
The fix in software was never to remove statements; it was structured
units whose composition is reviewable. A Virtual Network is the
candidate unit: a named, scoped declaration of connectivity and
Rules, whose mechanisms are a realization detail.

Three questions are open on this abstraction (see `proposals.md`,
P-28). How a Virtual Network is *defined*: a named container or a
predicate-defined set, and what connectivity and treatment semantics
it states explicitly rather than inheriting from its mechanisms. How
it is *rendered*: realized per Device by the compiler, and presented
and verified in the UI and drift reporting. And whether different
virtualization types (VLAN, routing instance, encapsulation) submit
to a *common treatment*: one model and one Driver contract with the
mechanism chosen per Device capability, or a mechanism-bound concept.

**L2** (Layer 2) and **L3** (Layer 3): See the next section for a
discussion of routing distribution which is really the important
matter.  Otherwise, we use L2 and L3 to refer to two other attributes:
(1) Fields in a packet (L2 header, L3 header) whose meanings are
determined by which protocols are implemented; and (2) the addresses
used (MAC, IP, etc) to identify Interfaces on Devices across a
network.

**BGP** (Border Gateway Protocol): An example routing protocol that
exchanges reachability information. We use it as a canonical example
of how a software process runs on switches with the goal of
distributing forwarding maps (addresses to interfaces, possibly with
packet modifications implied) across a network of switches.

### Addressing, L2 and L3

The differences between L2 and L3 as addressing layers are only clear
once specific protocols are given as context. But what is more
important, and often not addressed by layer-defining standards, is
the mechanism by which address mappings are distributed to switches.
This is, in fact, the key operational difference between the layers.
The imposition of structure on L3 addresses ("network" and "host"
parts) added more options and complexity for forwarding logic, for
example, adding locational associations to addresses.

Originally, L2 address mappings were discovered when the owner of an
address generated a packet and the receiver "learned" the mapping of
the source address; L3 address mappings were usually distributed
between instances of protocol processes running on each switch and,
logically, communicating "out of band".

Even this distinction has become blurred; for example EVPN uses BGP to
distribute L2 MAC addresses.

Because Allium is a controller, it must expose, in a flexible and
extensible way, whichever distribution protocols the substrate
supports, and provide an operational model of the resulting system.

### Flows and Treatment

**POP** (Point of Presence): An addressable entity on a network. This
is usually a process running on a Host, although a switch may also
have POPs. Note that the "presence" implies a particular Network on
which to be present; hence the POPs on a switch are usually present on
a "management" network, although that is simply another Network
instance from Allium's point of view. This does raise the question of
what network Allium will use and how it will bootstrap, a subject we
will defer to a separate document (see proposals.md, P-24).

It is easy and sometimes useful to identify a POP with a MAC or IP
address, for example. But here we want to allow for finer
granularity. One common choice is the tuple of L2 address, L3
address and L4 port. For RDMA, the queue pair (QP) number might be
used instead.

**Flow**: An ordered sequence of packets generated by one POP and destined
for one or more other POPs. The set of destinations is fixed for a
given Flow; a Flow with more than one destination is multicast.

As noted above, any given Device has its own set of forwarding tables.
Similarly, each Device will have state which maps a given packet to a
particular Flow based on local information. In the same way that
consistency between devices is responsible for proper forwarding
across a Network, consistent mapping of a given packet to a Flow
determines the success or failure of achieving a Treatment of a Flow
across a network.

**Flow Requirements**: What attributes are intended for the Flow. Examples
include latency, jitter and drop rate.

**Flow Class**: Often it's easier to identify all the Flows with the
same Flow Requirements together. These form a Flow Class. Devices
may not be able to tell individual Flows apart, so in practice they act on
Flow Classes; this also reduces the amount of state each device must
hold.

It should already be clear that there is a tradeoff between doing
independent processing of a packet at each switch versus allowing some
result of the processing of the packet to be conveyed between switches
along with the packet. There are common ways to **Mark** packets via
protocols that anticipate this need and define fields in their headers
to carry this information. Examples include DSCP and PCP. The ability
to deploy bespoke protocols already exists, for example on
P4-programmable switches and SmartNICs, and Allium should make it easy
to expose those. The model used by Wireshark for protocol
extensibility is worth keeping in mind.

This approach (of marking or allowing "ingress" processing to be
communicated across some part of the network) comes with efficiency
gains: one processing step is done early and later ones may be done
based on data carried in the packet. It also has security
implications: How do we establish the boundaries of trust across which
these values are respected? Finally, the approach does not alleviate
the need to ensure consistency in state across devices as the
interpretation of a Marking on a packet by a later device needs to be
done with the same semantics the original Device used when Marking it.

**SLO** (Service Level Objective): A measurable target for a Flow
Requirement, e.g. "99th percentile latency below 10µs" or "zero
drops".

**Treatment**: What actions are taken on a packet by a Device. This
includes being dropped, prioritized relative to other packets, and any
modifications to the packet.

The choice of forwarding path is a bit tricky; on the one hand it is
driven more by correctness for packet delivery and should be an
implementation detail for ensuring the packet arrives at the correct
destination. But that choice may have impacts on latency or other
target flow characteristics. We leave this for further study (see
proposals.md, P-25).

As we've already noted, devices operating on packets do not have
global knowledge. Achieving consistent mapping of a packet to a Flow
and then consistent treatment of that Flow is a state distribution
problem.

What we wish to achieve in the network is Treatment of packets during
their transit across multiple Devices resulting in the satisfaction of
the requirements for the packet's Flow. Thus, we view each Device as
applying a partial map from packet to the Treatment of the packet and
ask if the patching of these partial functions (across multiple
Devices) produces the desired Treatment of Flows across the network.
This idea is developed in [model/composition.md](model/composition.md).

### Intent and Administration

We identify the following concepts for reference.

**Intent**: The desired state of the network as expressed by users, as
opposed to the device configuration that realizes it.

**Rule**: A scoped specification for the Treatment of packets. Rules are
hierarchical based on their Scope.

**Scope**: The part of the network to which a Rule or an administrative
right applies (e.g. a fabric, a pod, a Virtual Network). The precise
semantics are an open question (see proposals.md, P-05).

**Tenant**: A user group to which administration of part of the network
(e.g. a Virtual Network) is delegated.

**Intended State**: What the network should look like, according to
Intent (e.g. the planned cabling and configuration).

**Discovered State**: What Allium has observed about the network (e.g.
Devices and Links found via LLDP).

**Operational State**: The current runtime state of the network, such as
link status, counters and queue depths.

### Controller and Observability

**Controller**: The Allium software that holds Intent, gathers state,
manages Devices and provides services for APIs and the User Interface.

**Telemetry**: State and metrics collected from Devices (and possibly
Hosts), such as interface and queue counters, used to determine
whether SLOs are being met.

**Dashboard**: A user interface view that summarizes the state and
performance of the network or a part of it, such as a Topology view or
a utilization heat map.

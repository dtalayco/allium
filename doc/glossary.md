# Allium Glossary

Short definitions of the terms Allium's documents use. Each entry is
a standalone answer, kept consistent across `background.md`,
`requirements.md`, the backlog and the ADRs. A "see" line points to
more detail. The definition here is the answer. Decision vocabulary
and the record workflow live in `adr/README.md`. Entries are
alphabetical.

**Admission**: The point where Allium takes a Device into managed
service. Before admission, the controller checks the Device against
its assumptions and capabilities. The detailed design is an open
decision (P-13). See ADR-0005.

**Apply**: The act of writing a plan's steps to the Devices, in
order. Each step reports ok or its error. A stopped apply leaves the
landed prefix on the switch, and the network's status says
partially-applied or failed.

**Assumption**: A claim Allium relies on about a Device or the lab
that it cannot prove, such as "Redis is reachable from the
controller" (A2). Assumptions are recorded in ADR-0005 with the
running table, and the checks at admission enforce them.

**Capability traits**: Small declarative statements of what a Device
or its Driver can do, such as "supports VLAN members" or "reads
counters." ADR-0004 keeps traits minimal: no negotiation, registry
or versioning in v1.

**Connection interface**: The boundary through which a Driver reaches
its Device and writes to it. The Driver owns the connection, so the
controller never hard-codes a transport. Writes stay step-based: an
ordered plan the Device can enforce. See ADR-0003.

**Discovered State**: What Allium has observed about the network,
such as Devices and Links found via LLDP. The POC's VLAN
verification calls the switch's report about one network `Observed`.
See `background.md`, "Intent and Administration."

**Drift**: The condition where the live network stops matching the
Intended State, usually because a person changed a device by hand.
Drift reporting is Allium's answer to it. On every poll the
controller compares what the Devices report against the Intended
State and declares the difference, per network, as a status and a
list of diffs. It declares drift and does not repair it. The POC
proves this in M4. See `poc.md`, M4 and G-12.

**Driver**: The package that lets Allium manage one kind of Device.
It binds the Device type, instantiates its interfaces, reaches the
Device over a connection interface, and declares what the controller
may do on it. ADR-0006 decomposes the Driver into four layers:
model, instantiation, access and management. That ADR is Proposed
pending owner approval. See ADR-0002 and ADR-0003.

**Intent**: The desired state of the network as expressed by users,
as opposed to the device configuration that realizes it. See
`background.md`, "Intent and Administration."

**Intended State**: What the network should look like according to
Intent: the planned configuration and cabling Allium aims to
realize. Verification compares it against what the Devices report.

**Managed Device**: A Device Allium has taken into service and can
control. Its lifecycle runs discovered, admitted, managed (ADR-0002).
A host is a Managed Device on the same footing as a switch. A Device
that no Driver controls yet is RO.

**Operational State**: The network's current runtime state, such as
link status, counters and queue depths. Allium polls it and uses it
to detect drift. See `background.md`, "Intent and Administration."

**Preview**: The dry run. Allium shows the exact steps it would
write to each Device, in enforcement order, before anything touches
the switch. Nothing reaches a Device until apply.

**RO (read-only)**: A Device the controller reads but does not
change. It is the floor of management: discovery and telemetry work,
writes do not. See ADR-0002 and ADR-0006.

**Virtual Network**: A named slice of the network that Allium
manages as one unit of intent. In the POC it is one leaf's VLAN with
its member ports, gateway subnet and taken addresses, and Allium
creates, previews, applies and verifies it as a whole. Whether the
Virtual Network is the controller's central abstraction is held open
as P-28.

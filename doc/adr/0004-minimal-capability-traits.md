# 0004: Capabilities stay minimal — traits, grown from need

- **Status:** Accepted
- **Date:** 2026-12-07
- **Deciders:** plan approval 2026-12-07, carrying P-22's leaning and
  background.md's warning about "a black hole of administrivia"

## Context

background.md carries a standing warning on the terms Driver and
Capability: the capability model can become administrivia that drowns
the initial effort, and an earlier draft's claim that the capability
schema is "critical" was withdrawn. P-22's leaning: minimal and grown
from need, in a traits shape (no type hierarchy), with no negotiation,
shared registry or versioning in v1.

The POC already produced the real requirement list, without naming it:
what the SONiC Driver exercises today (interfaces and their state, LLDP
neighbors, interface counters, interface addresses, virtual-network
state, VLAN members and the VLAN interface's gateway, taken-address
restore) and what a host Driver will need (interface addressing up and
down, routes). That is the v1 requirement evidence.

## Decision

v1 capabilities are a **minimal enumerated trait set**, grown from what
Drivers actually need — the first entries are exactly the verbs above
(`interfaces-state`, `lldp-neighbors`, `interface-counters`,
`interface-addresses`, `virtual-network-state`, `vlan-members`,
`svi-gateway`, `interface-addressing`), expressed as traits with no
type hierarchy. There is **no capability negotiation, no shared
registry and no per-trait versioning in v1**. The schema lives in
`model/overview.md` until it outgrows that document.

The minimal set is checked on paper against a host NIC and a DPU, so
the schema is not SONiC-shaped by accident. An operation a Device does
not support surfaces as `ErrUnsupported` (the Driver contract's rule)
until a trait says otherwise; the core plans steps from traits, not
from device types.

## Consequences

- The Driver contract stays small; capability data is part of the
  model, so Modules can check feasibility before writing Intent (this
  reinforces P-23's leaning without deciding it).
- Adding a trait is a model change with a named requirement behind
  it, not a registry process.
- If the trait set outgrows `model/overview.md`, it splits into
  `model/capabilities.md` (plan.md's proposed document set already
  allows for that).
- P-22's entry reduces to this ADR.
- ADR-0006 intersects traits with the access envelope: a trait absent
  means the Device cannot; an access that cannot reach the function is
  an envelope limit, not a trait.

## Pointers

- P-22 (capability schema), background.md's TODO on driver and
  capability terms, `doc/poc-notes/m0-sonic-access.md` (the assumptions
  table is the same discipline applied to assumptions)
- `poc/internal/driver/driver.go` (the verbs the traits enumerate),
  `doc/adr/0003-driver-connection-interface.md` (steps planned from
  traits)
- ADR-0006 (the Driver's four layers; traits intersect the access
  envelope)
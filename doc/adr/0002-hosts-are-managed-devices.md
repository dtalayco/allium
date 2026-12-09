# 0002: Hosts are Managed Devices

- Status: Accepted
- Date: 2026-12-07
- Deciders: project owner. The direction is recorded in #60 after the
  M4 merge: hosts "be potentially managed devices meaning they should
  have a model in the controller (driver) and the driver should have
  connection interfaces." Plan approval 2026-12-07.

## Context

M4's non-goal kept hosts out of the managed set. The controller writes
the switch side of a Virtual Network and nothing else, so attached
hosts get no addresses until a human or a lab script moves them
(`poc/lab/vn-readdress.sh`). Issue #58 (create the VLAN interface on
member hosts at apply) is the first feature that needs host writes.
The owner's direction is that hosts belong in the controller's model
on the same footing as switches, with a Driver that owns a connection
interface. P-03's leaning pointed the same way: hosts first-class in
the model from the start, an agent later as an optional driver.

Without this decision, #58 would either hard-wire a host mechanism
into the write path or leave hosts as a manual step forever.

## Decision

Hosts appear in Allium's model as **Devices**. Their lifecycle is:
discovered, admitted, managed. Discovery reads Intended topology
attachments today, and LLDP or ARP/ND when a Device reports them. A
Device is RO until a Driver can control it. A host becomes managed
when its Driver reports a working connection.

Host control goes through a **host Driver** beside the SONiC and fake
Drivers, implementing the same Driver contract (ADR-0003). The first
connection implementation is the POC's: SSH or `docker exec`, an
unrestricted root shell, which the owner stated is fine for
development (#58). The Allium agent (#61) is a later connection
implementation behind the same interface, not a rewrite.

## Consequences

- #60 implements the seam: the host Device model and lifecycle, the
  host Driver, and the connection interface with the root shell as
  its first implementation.
- #58's host-side writes go through the host Driver as steps with
  preview, never as ad hoc shell calls in the write path.
- The topology and the UI carry hosts as Devices. "Hosts as Devices,
  read-only first" (the predicted S-3/M5 ask) is realized by this
  ADR.
- The lab scripts' patterns are carried over, not discarded:
  idempotent in/out, per-scene state files and restore-on-failure
  become the Driver's behavior.
- The agent's auth and functional boundaries (#61) remain a later
  decision. This ADR fixes the seam it plugs into.
- ADR-0006 places this lifecycle on the management spectrum: managed
  means the controller executes functions beyond the read-only rung,
  and RO is that rung.

## Pointers

- #60 (hosts as managed Devices), #58 (the first feature needing host
  writes), #61 (the agent), P-03 (host / edge participation)
- ADR-0006 (the Driver's four layers: model, instantiation, access,
  management)
- `poc/internal/driver/driver.go` (the contract this extends),
  `poc/lab/vn-readdress.sh` (the patterns carried over),
  `doc/poc-notes/m4-vlan-matrix.md` (what a host needs at apply and
  delete, measured)
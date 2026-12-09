# 0003: Drivers own a connection interface; writes stay step-based

- Status: Accepted
- Date: 2026-12-07
- Deciders: project owner. The direction is recorded in #60 ("the
  driver should have connection interfaces"). Plan approval
  2026-12-07.

## Context

The Driver contract (`poc/internal/driver/driver.go`) gives reads:
Interfaces, Neighbors, Counters, Addresses, VirtualNetworkState. It
carries one write verb, `Apply(ctx, steps []vnet.Step)`, added by M4.
But the way a Driver **reaches** its Device is hard-wired inside each
driver package. The SONiC driver dials Redis directly
(`redis.New(cfg.Addr)` in `poc/internal/driver/sonic/sonic.go`). The
lab notes flag that as the assumption to retire: A2 in
`doc/poc-notes/m0-sonic-access.md`. Redis is not exposed on stock
SONiC; the supported remote paths are gNMI and SSH. Hosts have no
Driver at all: the POC moves them with lab scripts over
`docker exec` and ssh.

Issue #60 states the risk plainly. If #58's code calls `docker exec`
directly, the mechanism becomes the architecture and the agent
migration gets harder.

## Decision

Two rules for every Driver, switches and hosts alike:

1. **The connection is an interface the Driver owns.** How a Driver
   reaches its Device is an interface with named implementations, not
   a hard-wired mechanism. Redis, gNMI or SSH for switches; SSH or
   `docker exec` (root shell) for hosts in development; the Allium
   agent (#61) later for hosts. The core never names a mechanism.
2. **Writes stay step-based for every Device type.** The
   `vnet.Step` and `StepResult` pattern is the write contract, not a
   VLAN-specific accident: a plan of steps, per-step results, preview
   before apply. A host Driver's writes are steps, so #58's host side
   previews like the switch side does.

An operation a Driver does not implement returns `ErrUnsupported`, the
rule the contract already carries. Capability data (ADR-0004) is what
tells the core which steps to plan.

ADR-0006 places this interface at layer 3 of the Driver's four layers,
and the step-based writes at layer 4's exercise mechanism. There,
`ErrUnsupported` gains its three-way reason: trait absent, outside the
access envelope, or below the exercised management rung.

## Consequences

- #60 defines the host Driver against this contract, with the root
  shell as one connection implementation.
- The SONiC driver's Redis dial becomes one connection implementation.
  Retiring A2 (gNMI or SSH) is a new implementation, not a rewrite,
  and P-11 stays open on which protocol wins.
- The agent (#61) is a connection implementation behind the same
  interface; its auth and functional boundaries ride on it.
- P-12 (driver packaging) stays open: the contract is fixed now, the
  packaging is not.
- P-23 (Driver/Module integration) stays open: this ADR fixes the
  Driver side, and how Modules consume the model is a separate
  decision.

## Pointers

- #60 (the seam), #58 (the first host steps), #61 (the later
  connection implementation), P-11, P-12, P-23
- ADR-0006 (the Driver's four layers; this interface is layer 3)
- `poc/internal/driver/driver.go`, `poc/internal/driver/sonic/sonic.go`
  (the hard-wired connection today),
  `poc/internal/driver/sonic/apply.go` (the step-based write),
  `doc/poc-notes/m0-sonic-access.md` (A2, the assumption to retire)
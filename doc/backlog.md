# Allium feature backlog

Each row of this document maps an area of `doc/requirements.md` to
the feature it implies, and to where that work is tracked: a filed
issue, an open proposal, an ADR, or shipped POC evidence. Pending
rows are blocked on a decision or a phase. They are not forgotten
work. The ordered plan lives in `doc/plan.md`, and the decisions live
in `doc/proposals.md` and `doc/adr/`. Terms used here are defined in
[glossary.md](glossary.md).

## Shipped in the POC (evidence, not backlog)

- Virtual Network create, preview, apply and delete with drift
  reporting. Shipped in M4, PR #56.
- Interface counters, rates and the heat map. Shipped in M2 and M3.
- LLDP neighbor discovery and chassis mapping. Shipped in M1.
- The verification and ledger pattern. Shipped in the matrix run,
  PR #63.
- The Driver contract with reads and step-based `Apply`. Shipped in
  M1 through M4.

## Next, in order

1. **#60 hosts as managed Devices.** The host model and lifecycle,
   the host Driver, and the connection interface, on the seam of
   ADR-0002 and ADR-0003, with ADR-0006 (Proposed) as the working
   layering. The first connection implementation is the root shell.
2. **#58 host-side VLAN interface at apply.** It goes through #60's
   seam, so the host side previews like the switch side. The
   v6-keep decision comes from the matrix note, and #64 is related.
3. **#68 controller restart persistence.** The named sharp edge:
   after a restart, deletes restore nothing and VLAN IDs can
   collide.
4. **#61 the host agent.** When it rises to near-term. Its allow-list
   is the management rung set of ADR-0006 layer 4.

## Filed, awaiting a trigger or an upstream taker

- **#64** v6 VLAN gateways. A model decision, P-28 adjacent.
- **#65** tagged host VLAN members. The model and driver need a
  tagging mode first.
- **#66** spanning Virtual Networks. The M6 candidate.
- **#67** per-cell throughput and latency. The stretch measurement.
- **#15** sonic-lab feature requests. For the owner to take upstream.
- **#22** LLDP alias resolution. Retires assumption A7.

## Pending open proposals (not filed until decided)

| Requirements | Work | Proposal |
|---|---|---|
| R-030, R-031 | rule hierarchy and conflict | P-05 |
| R-032, R-036 | service classes and SLOs | P-07, P-15 |
| R-033 | flow identification | P-06 |
| R-010, R-039 | intent expression and API style | P-04, P-16 |
| R-025, NFR-005 | southbound protocol and packaging, retiring A2 | P-11, P-12 |
| R-023 to R-029 | Driver / Module integration | P-23 |
| R-019, R-020 | identity, naming, admission | P-13 |
| R-042, NFR-004 | authorization and delegation depth | P-18 |
| R-005, R-006, R-040 | Virtual Network definition and rendering | P-28 |
| NFR-002 | v1 scope and scale | P-01 |

## Pending phases and model work (not filed as issues)

- **R-012** the device lifecycle state machine. Phase 3,
  `model/lifecycles.md`.
- **The schema detail of ADR-0006**: the consumer gate, per-layer
  schemas and model-to-instance tails. Phase 3, `model/overview.md`.
- **NFR-008** composition checks and emergent behavior. The M5 spike,
  with `model/composition.md` drafted.
- **NFR-001** headless-first verification. A Phase 6 spike design.
- **R-021** admission assumption checks. These come after the P-13
  admission design, and the checks enforce ADR-0005's claim at
  admission.

## ADR record (implementation tracked above)

- ADR-0001 records architecture decisions. ADR-0002 makes hosts
  Managed Devices. ADR-0003 gives Drivers a connection interface and
  keeps writes step-based. ADR-0004 keeps capability traits minimal.
  ADR-0005 states the assumptions about managed Devices. These five
  are Accepted.
- ADR-0006 defines the Driver's four layers and their schema
  discipline. It stays Proposed until the owner approves it.
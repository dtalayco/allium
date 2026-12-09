# Allium feature backlog

How to read this: each row maps an area of `doc/requirements.md` to
the feature it implies and to where that work is tracked — a filed
issue, an open proposal, an ADR, or shipped POC evidence. "Pending"
rows are blocked on a decision or a phase, not forgotten work. The
ordered plan lives in `doc/plan.md`; the decisions live in
`doc/proposals.md` and `doc/adr/`.

## Shipped in the POC (evidence, not backlog)

- Virtual Network create, preview, apply and delete with drift
  reporting — M4, PR #56.
- Telemetry: interface counters, rates and the heat map — M2 and M3.
- Discovery: LLDP neighbors and chassis mapping — M1.
- The verification and ledger pattern — the matrix run, PR #63.
- The Driver contract with reads and step-based `Apply` — M1 through
  M4.

## Next, in order

1. **#60 hosts as managed Devices** — the host model and lifecycle,
   the host Driver, and the connection interface, on the seam of
   ADR-0002, ADR-0003 and ADR-0006. First connection implementation:
   the root shell.
2. **#58 host-side VLAN interface at apply** — through #60's seam, so
   the host side previews like the switch side. The v6-keep decision
   comes from the matrix note; #64 is related.
3. **#68 controller restart persistence** — the named sharp edge:
   deletes restore nothing after a restart and VLAN IDs can collide.
4. **#61 the host agent** — when it rises to near-term. Its allow-list
   is the management rung set of ADR-0006 layer 4.

## Filed, awaiting a trigger or an upstream taker

- **#64** v6 VLAN gateways — a model decision; P-28 adjacent.
- **#65** tagged host VLAN members — the model and driver need a
  tagging mode first.
- **#66** spanning Virtual Networks — the M6 candidate.
- **#67** per-cell throughput and latency — the stretch measurement.
- **#15** sonic-lab feature requests — for the owner to take upstream.
- **#22** LLDP alias resolution — retires assumption A7.

## Pending open proposals (not filed until decided)

| Requirement | Work | Proposal |
|---|---|---|
| R-030, R-031 | rule hierarchy and conflict | P-05 |
| R-032, R-036 | service classes and SLOs | P-07, P-15 |
| R-033 | flow identification | P-06 |
| R-010, R-039 | intent expression and API style | P-04, P-16 |
| R-025, NFR-005 | southbound protocol and packaging; retires A2 | P-11, P-12 |
| R-023–R-029 | Driver / Module integration | P-23 |
| R-019, R-020 | identity, naming, admission | P-13 |
| R-042, NFR-004 | authorization and delegation depth | P-18 |
| R-005, R-006, R-040 | Virtual Network definition and rendering | P-28 |
| NFR-002 | v1 scope and scale | P-01 |

## Pending phases and model work (not filed as issues)

- **R-012** the device lifecycle state machine — Phase 3,
  `model/lifecycles.md`.
- **The schema detail of ADR-0006** (the consumer gate, per-layer
  schemas, model-to-instance tails) — Phase 3, `model/overview.md`.
- **NFR-008** composition checks and emergent behavior — the M5 spike;
  `model/composition.md` is drafted.
- **NFR-001** headless-first verification — a Phase 6 spike design.
- **R-021** admission assumption checks — after the P-13 admission
  design; the checks enforce ADR-0005's claim at admission.

## Decided (ADRs; implementation tracked above)

- ADR-0001 record architecture decisions; ADR-0002 hosts are Managed
  Devices; ADR-0003 Drivers own a connection interface and writes stay
  step-based; ADR-0004 minimal capability traits; ADR-0005 assumptions
  about managed Devices; ADR-0006 the Driver's four layers and their
  schema discipline.
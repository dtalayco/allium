# Allium Requirements

## Overview

Allium is an open source network controller for SONiC switches, with
a focus on clean abstractions independent of specific protocols and
implementations of them. The architecture supports a driver-like
model for adding support for new devices that support these
abstractions.

Any network controller is built on a set of abstractions of what a
network is and how it should work. This document defines them for
Allium, as numbered, testable requirements. The abstractions in turn
drive the UI, UX and APIs Allium exposes, and they determine the
interfaces a device must support to integrate with an Allium
deployment.

Driven by AI deployments, which generally bind end devices and their
interfaces tightly to network functionality, Allium leverages this and
provides an abstraction for edge devices and interfaces. That is what
allows Allium to address end-to-end traffic properties.

How to read this document:

- **Personas** say who operates Allium and what each wants.
- **Use cases** are end-to-end narratives. Each carries a status:
  what the POC has proven, and what an open proposal still shapes.
- **Functional requirements** are numbered `R-xxx`, grouped by area.
- **Non-functional requirements** are numbered `NFR-xxx`.
- **Non-goals** rule things out for v1 explicitly.
- The **dependencies table** says which open proposals shape which
  requirements, so a requirement is never mistaken for a settled
  design. `doc/proposals.md` holds the open decisions; `doc/adr/`
  holds the decided ones.

Definitions and background live in `background.md`. The Virtual
Network as the controller's central abstraction, and its three open
questions, are framed there and in P-28.

## Personas

**Fabric operator.** Builds and runs the fabric: bare switches,
cabling, underlay. Wants discovery and admission they can trust,
changes previewed before they land, and a clear answer when the
network drifts.

**Tenant / ML-platform admin.** Administers one Virtual Network or
slice. Wants delegated rights over it, visibility into whether their
slice meets its targets, and no access to, or knowledge of, the rest
of the fabric beyond what delegation gives.

**SRE / on-call.** Runs incidents. Wants drift and SLO violations
surfaced with the devices and hops involved, root cause where the
composed model can give it, and changes that cannot make things
worse than they are.

**Automation (CI/CD, schedulers).** Applies intent programmatically.
Wants everything the UI can do available through the API, declarative
and idempotent operations, and watch streams instead of polling.

## Use cases

**UC-01: Bring up a spine-leaf AI fabric from bare SONiC switches.**
Switches are discovered or pre-registered, admitted, and the intended
topology is reconciled against discovered links. The underlay routes.
Status: discovery and the underlay are proven (M1, M2); admission
policy and identity await P-13.

**UC-02: Attach hosts to a Virtual Network and see them work.** An
operator picks member ports, previews the plan, applies it, and the
hosts come up with addresses on the network without a manual step.
Status: the switch side is proven (M4); the host side awaits #60 and
#58 through the seam of ADR-0002 and ADR-0003.

**UC-03: Apply a change and verify the network behaves as intended.**
Preview shows what will change; apply writes it; verification reports
whether observed state matches intent, per Device and per Virtual
Network. Status: preview, apply and drift are proven (M4); the
independent-verification pattern is proven by the matrix run's ledger.

**UC-04: Delegate a Virtual Network to a tenant team.** Rights over
one Virtual Network delegate to a tenant without granting the fabric.
Status: awaits P-05 (scope) and P-18 (authorization).

**UC-05: Detect and root-cause an SLO violation.** A service class
misses its target; Allium reports which devices and hops contribute,
and which flow classes are affected. Status: counters and rates are
proven (M2); the SLO and root-cause layers await P-07 and P-15.

**UC-06: Replace a failed leaf.** A leaf dies; its identity rebinds to
replacement hardware; the config it held is restored or re-applied;
traffic returns. Status: the restore-exactly pattern is proven (taken
addresses, M4); identity and naming await P-13.

**UC-07: Give a training job a lossless, low-latency slice across 64
hosts.** A flow class carries the job's traffic with stated targets;
hosts mark and the network honours. Status: a validation case, not a
v1 deliverable. `docker-sonic-vs` does not model queuing realistically,
and the treatment layer awaits P-07; host participation awaits the
agent (#61).

## Functional requirements

### Model

- **R-001** Allium models Devices (switch, host, appliance), their
  Interfaces, and the Links between them. Device types are strongly
  typed with no strict hierarchy; a deployer may define type
  relationships.
- **R-002** Every Device carries three state layers: Intended,
  Discovered and Operational. The layers stay separate and are
  reconciled; they are never merged into one.
- **R-003** Interfaces include physical interfaces, sub-interfaces,
  link aggregates, VLAN members, VLAN interfaces (SVIs) and host
  interfaces.
- **R-004** Hosts are Devices with a lifecycle of discovered,
  admitted, managed. A Device is read-only until a Driver can control
  it. (ADR-0002)
- **R-005** A Virtual Network is a named, scoped logical Network over
  a Network: membership, explicit addressing and connectivity claims,
  and Rules. The mechanisms that realize it are a realization detail.
  (Definition details await P-28.)
- **R-006** A Virtual Network states its semantics explicitly. The
  model never infers them from the realizing mechanism: a VLAN is an
  L2 domain, but it is not an isolation wall, and the model says so
  rather than inheriting claims from the mechanism. (Measured:
  `doc/poc-notes/m4-vlan-matrix.md`.)
- **R-007** Flow Classes and Treatments are model objects. A
  Treatment is an uninterpreted value until P-07 settles its
  specification level.
- **R-008** Rules attach to a Scope. Scope semantics await P-05.
- **R-009** Each Device and Driver exposes a minimal trait set as its
  capabilities. Traits grow from real Driver requirements; v1 carries
  no negotiation, registry or versioning. (ADR-0004)
- **R-010** Intended State is declarative, diffable, and previewable
  before apply. (Proven: M4's plan and preview.)
- **R-011** The model extends without core changes. Protocols and
  header fields are described internally in a dissector-style form, so
  opening a registry later is not a redesign. (P-26 leaning.)

### Lifecycles

- **R-012** Device lifecycle: unknown, discovered, admitted,
  configured, operational, draining, retired.
- **R-013** Host lifecycle: discovered from Intended attachments
  today, and from LLDP or ARP/ND when a Device reports them; admitted;
  managed when its Driver reports a working connection. (ADR-0002)
- **R-014** Virtual Network lifecycle: created, planned, applied,
  verified or drifted, deleted.
- **R-015** Delete restores exactly what create took: taken switch
  addresses, VLAN state, and host addresses and routes.
- **R-016** Rule lifecycle: proposed, admitted with conflict check,
  applied, superseded or withdrawn. (Depends on P-05.)
- **R-017** After a controller restart, Intended State is re-read or
  reconciled at boot, and the controller declares drift rather than
  pretending the network is as it left it. (#68)

### Discovery and admission

- **R-018** Devices and links are discovered where the Device reports
  them (LLDP). Hosts without LLDP enter through Intended attachments,
  and the model records which source populated each field.
- **R-019** Admission supports manual approval and a pre-registered
  allowlist (serial or MAC) in v1. (P-13 leaning.)
- **R-020** Device identity has four layers: an immutable internal ID,
  a hardware identity, an operator-assigned name, and a path under
  scope. Moves and replacements change names and paths, never the
  internal ID. (P-13 leaning.)
- **R-021** Allium's product claim about managed Devices is level 2:
  a stock device plus standard configuration any operator could
  apply. Assumptions beyond it are recorded in the running assumptions
  table, tagged Standard, Lab only or Agent, and retired one at a
  time. (ADR-0005)
- **R-022** Discovery proposes intent; it never silently overwrites
  Intended State. (P-08 leaning.)

### Device access (Drivers)

- **R-023** A Driver gives the core reads: interfaces and their state,
  LLDP neighbors, counters, interface addresses, and Virtual Network
  state.
- **R-024** Writes are step-based: a plan of steps, per-step results,
  preview before apply. This holds for every Device type, switches and
  hosts alike. (ADR-0003)
- **R-025** The connection a Driver uses is an interface the Driver
  owns. The core never names a mechanism. (ADR-0003)
- **R-026** An operation a Driver does not implement returns
  ErrUnsupported until a trait says otherwise. (ADR-0003, ADR-0004)
- **R-027** Host Drivers ship with a root-shell connection
  implementation (ssh or `docker exec`) for development. The Allium
  agent is a later implementation of the same interface, not a
  rewrite. (ADR-0002, ADR-0003; #60, #61)
- **R-028** Drivers are safe for concurrent use and checked against a
  shared contract test. (Proven: `drivertest`.)
- **R-029** Applying a Virtual Network writes the switch side and the
  host side through the same step contract, and the host side
  previews like the switch side. (#58 through ADR-0003)

### Rules and treatment

- **R-030** A Rule is a scoped specification for the Treatment of
  packets, hierarchical by scope.
- **R-031** Overlapping same-level rules are rejected unless given an
  explicit priority; a parent constrains a child and a child refines
  within it. (P-05 leaning.)
- **R-032** Treatment is specified as named service classes with SLO
  targets, mapping to vetted mechanisms. Allium configures mechanisms
  and verifies outcomes; it does not promise them. (P-07 leaning.)
- **R-033** Flow identification classifies at the edge and carries a
  mark by default; core devices act on the mark; host-marked flows are
  used when a host Driver is present. (P-06 leaning.)
- **R-034** A default best-effort treatment exists from day one.

### Telemetry and SLO

- **R-035** v1 collects streaming device counters (interfaces, queues)
  and sampled flows. (P-15 leaning.)
- **R-036** SLO indicators are derived metrics per service class.
  Violations are reported with the devices and hops involved. (P-15.)
- **R-037** Host-side measurement (NIC counters, application reports)
  arrives with the host Driver. (P-15 leaning; ADR-0002)
- **R-038** Alerting is extensible: alert rules and notifications are
  pluggable.

### Northbound API, UI and administration

- **R-039** The northbound API is resource-oriented with watch streams,
  defined once and exposed as both gRPC and REST. The CLI and the UI
  are clients of it only. (P-16 leaning.)
- **R-040** The UI renders topology, a utilization heat map, and
  Virtual-Network-filtered views; selecting a Virtual Network scopes
  those views. (A proven subset: M4's panel and the heat map.)
- **R-041** The UI never shows a number the API does not back, and
  never implies a write it does not make. (#58 acceptance.)
- **R-042** Administration is hierarchical: rights over a Virtual
  Network or a sub-network delegate downward. (P-18 leaning; depends
  on P-05.)
- **R-043** Every operation the UI offers is available to automation
  through the API. Nothing is UI-only.
- **R-044** Drift is reported per Device and per Virtual Network, and
  verified independently of the write path that caused it. (Proven
  pattern: M4's verification and the matrix run's ledger.)

## Non-functional requirements

- **NFR-001** Headless-first: forwarding keeps working while the
  controller is down. The network never depends on the controller for
  forwarding. (P-09 leaning, as a hard requirement.)
- **NFR-002** v1 scale: tens of switches and hundreds of interfaces;
  the model does not cap out below thousands. (Pending P-01.)
- **NFR-003** Controller HA: v1 ships a single instance with a clean
  seam for HA. No consensus in v1.
- **NFR-004** Security: authn/authz design awaits P-18. Device
  credentials and trust follow `design/security.md`. Host control
  boundaries are enforced by the agent when it exists.
- **NFR-005** Upgradability: SONiC schema differences across releases
  are contained in the Driver's connection implementation. The core
  model does not track release internals. (Assumption A4 risk; P-11.)
- **NFR-006** Allium is observable: controller events, apply logs and
  verification results are queryable while it runs. (Proven: the
  events API.)
- **NFR-007** Testable: an end-to-end environment in CI (containerlab
  or sonic-lab) exercises discovery, apply, drift and teardown.
- **NFR-008** Emergent behavior is checked where data allows: the
  composed model runs consistency checks such as no buffer-dependency
  cycle and no correlated hashing across tiers. (The Thesis;
  `model/composition.md`.)

## Non-goals for v1

- Multi-vendor from day one. (P-01.)
- A production-quality UI. The POC UI is a proof, not a product.
- QoS mechanism configuration and full treatment compilation. P-07
  awaits, and `docker-sonic-vs` does not model queuing realistically.
- Virtual Networks spanning leaves. M6 (#66) awaits its decision.
- Circuit switching and optical implementation. P-02 leans
  model-compatible only.
- Host NIC QoS control and host-side marking. The agent comes later
  (#61).
- WAN.
- Controller HA and distribution in v1; the seam only (NFR-003).
- Automatic drift remediation. v1 reports drift and remediates it
  manually. (P-08.)

## Dependencies on open proposals

A requirement is never mistaken for a settled design because this
table says what shapes it.

| Area | Requirements | Shaped by |
|---|---|---|
| v1 scope and scale | NFR-002, the non-goals | P-01 |
| Scope and rule hierarchy | R-008, R-016, R-030, R-031 | P-05 |
| Treatment specification | R-007, R-032 | P-07 |
| Flow identification | R-033 | P-06 |
| Intent expression and API style | R-010, R-039 | P-04, P-16 |
| Virtual Network definition and rendering | R-005, R-006, R-040 | P-28 |
| Southbound protocol and driver packaging | R-025, NFR-005 | P-11, P-12 |
| Driver / Module integration | R-023 through R-029 (consumer side) | P-23 |
| Identity and admission | R-019, R-020 | P-13 |
| Telemetry sources and storage | R-035, R-036 | P-15 |
| Authorization and delegation depth | R-042, NFR-004 | P-18 |
| Management network and bootstrap | R-018, NFR-005 | P-24 |

## Traceability

Use cases to requirements:

- UC-01: R-012, R-018 through R-022.
- UC-02: R-004, R-027, R-029.
- UC-03: R-010, R-014, R-044.
- UC-04: R-042.
- UC-05: R-035 through R-038.
- UC-06: R-015, R-020.
- UC-07: R-032, R-033, R-037.

Decisions this document builds on: ADR-0001 through ADR-0005
(`doc/adr/`). Proven patterns it cites carry their issue or PR numbers
inline, so a reader can follow each claim back to the POC run that
earned it.
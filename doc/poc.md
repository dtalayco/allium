# Allium Proof of Concept

*Status: draft outline for discussion.*

## Purpose

The design work (background.md, model/composition.md, proposals.md)
answers *what* Allium should be. The proof of concept (POC) is the
second line of work. It builds a small, end-to-end slice of a
controller to learn *how* the pieces fit together:

* how configuration and state are represented in code;
* how the controller talks to SONiC switches;
* how state flows from devices to a user interface;
* how the formal model can be used by running code;
* what test infrastructure the project needs.

The POC is a learning vehicle, not the MVP (plan.md, Phase 7). Code
may be rewritten or discarded. What must survive is what we learn,
written up as notes that feed the proposals and the plan.

The POC runs against [sonic-lab](https://github.com/mestery/sonic-lab):
`docker-sonic-vs` switches and Debian host containers, wired by the
webmesh patch panel, with BGP fabric routing via FRR. `tgen` generates
spine-leaf, mesh and ring topologies with hosts and parallel links.

## Sample Application: Link Heat Map

The driving application is a **link utilization heat map**: a live
view of the topology in which each Link is colored by its current
utilization. It is a good first application because it:

* needs discovery (which Devices and Links exist), telemetry (counters
  over time) and a UI, so it exercises most of the stack;
* is read-only, so the POC can be useful before it configures
  anything;
* is a *Detect*-level tool in the sense of background.md, and can show
  Emergent Behavior directly. With parallel links (`tgen -links`),
  ECMP imbalance and polarization are visible on the map.

## Goals

Each goal has a demonstrable outcome.

**G-1. Bring up a lab reproducibly.** One command brings up a
sonic-lab topology (initially 2 spines, 4 leaves, 1 host per leaf)
plus the controller. One command tears it down.

**G-2. Inventory.** The controller connects to every switch on its
management interface and builds an inventory: Devices, Interfaces,
and their admin and oper state.

**G-3. Topology discovery.** The controller builds the set of Links
from LLDP neighbor data and holds it as Discovered State. It compares
that against an Intended topology (from the sonic-lab `topology.yml`)
and reports differences.

**G-4. Telemetry.** The controller polls interface counters at a
fixed interval (e.g. 1–5 s), computes rates per Interface and per
Link, and keeps a short history.

**G-5. Northbound API.** A small HTTP/JSON API exposes inventory,
topology, Link utilization and differences from intent. It also
streams updates, for example via server-sent events or WebSocket.

**G-6. Heat map UI.** A browser view shows the topology, with Links
colored by utilization and updated live. Clicking a Link or Device
shows its details.

**G-7. Traffic and events.** Scripts generate traffic between hosts
(e.g. iperf3) and flap Links through the webmesh API. The heat map
and the discrepancy report respond within a few polling intervals.

**G-8. One write path.** The controller pushes one kind of
configuration to switches and verifies it. Interface IP addressing is
a good candidate, since sonic-lab currently applies it with
`apply-addressing.sh`. The controller would take that over: hold the
addressing as Intended State, apply it, and report drift.

**G-9. Model in code.** The code has explicit types for Device,
Interface, Link (bidirectional, per model/composition.md) and the
three kinds of state (intended, discovered, operational). A Driver
interface separates the SONiC-specific code from the core.

**G-10. Tests.** Unit tests run without a lab, using a fake Driver.
An integration test brings up a small lab and checks G-2 through G-4.
Both run in CI where feasible (sonic-lab already has a GitHub
Actions workflow that brings up a lab).

### Stretch goals

**S-1. A first static check.** Implement one check from
model/composition.md against the live configuration. ECMP hash
correlation is the natural one, because the heat map can show the
effect it predicts.

**S-2. Link contract check.** Verify a simple link contract, such as
matching MTU or matching DSCP-to-queue maps on both ends of every
Link.

**S-3. Second Driver stub.** A host Driver (Linux `ip` and `ethtool`)
for the host containers, so hosts appear as Devices and the edge is
in the model (P-03).

## Non-Goals

* High availability, persistence beyond restarts, scale.
* Security beyond what the lab needs (no auth on the API).
* A general Rule or Intent language (P-04, P-05).
* Treatment configuration (QoS, PFC). `docker-sonic-vs` does not model
  the data plane's queuing behavior realistically anyway.
* Production-quality UI.

## Architecture Sketch

```
  Browser (heat map UI)
        │  HTTP/JSON + event stream
  ┌─────▼──────────────────────────────────────────────┐
  │  Northbound API                                    │
  ├────────────────────────────────────────────────────┤
  │  Core                                              │
  │   model: Device, Interface, Link, state layers     │
  │   inventory · topology · telemetry · diff (intent) │
  ├────────────────────────────────────────────────────┤
  │  Driver interface                                  │
  │   SONiC driver          fake driver (tests)        │
  └─────┬──────────────────────────────────────────────┘
        │  management network
  sonic-lab switches (docker-sonic-vs)  ·  hosts  ·  webmesh API
```

### Southbound options

The POC needs to answer P-11 in practice, at least for SONiC. In
order of increasing effort:

1. **Redis databases directly.** SONiC keeps configuration in
   CONFIG_DB, state in APPL_DB and STATE_DB, and counters in
   COUNTERS_DB, all in Redis. This is the fastest way to start, and
   it is how much of SONiC's own tooling works.
2. **gNMI.** The standard streaming telemetry and configuration
   interface. It is the better long-term choice, but SONiC support
   varies by image and must be checked in `docker-sonic-vs`.
3. **SONiC CLI over ssh / `docker exec`.** Simple but fragile. Use it
   only as a fallback.

**Recommendation:** start with Redis behind the Driver interface, and
make "try gNMI against docker-sonic-vs" an early, time-boxed task.
This is the SONiC southbound spike from plan.md, Phase 6.

### Early risks to check

* Whether `docker-sonic-vs` populates COUNTERS_DB for front-panel
  ports with real values as traffic flows. The heat map depends on it.
* Whether LLDP runs and reports neighbors in sonic-lab.
* How the controller reaches switch management interfaces: from a
  container on the same Docker network, or from the host.
* Host containers do not include iperf3 today.

## Milestones

| Milestone | Content | Goals |
|---|---|---|
| **M0: Skeleton** | Repo layout, language and build, CI with lint and unit tests, fake Driver, a `make topo-up` that wraps sonic-lab | G-1, G-10 (unit) |
| **M1: Read the network** | SONiC Driver (Redis), inventory, LLDP topology, API endpoints for both | G-2, G-3, G-5 |
| **M2: Telemetry** | Counter polling, rates, history, event stream | G-4, G-5 |
| **M3: Heat map** | Web UI with live topology and Link utilization; traffic and link-flap scripts | G-6, G-7 |
| **M4: Write path** | Controller-managed interface addressing, intended vs. discovered diff | G-8 |
| **M5: Model checks** | ECMP correlation check, link contract check | S-1, S-2 |

Each milestone ends with a short demo script and a note on what was
learned (see below).

## What the POC Feeds Back

Each milestone produces a short write-up in `doc/poc-notes/` covering:

* what worked and what did not;
* which proposals it informs (P-11, P-16, P-17, P-22 and others), and
  how;
* what it suggests for the model (model/composition.md).

## POC Decisions

These are POC decisions only. They are provisional and do not settle
the corresponding proposals.

1. **Language: Go.** It fits sonic-lab (also Go), the gNMI ecosystem
   and a single static binary. This informs P-17 but does not decide
   it.
2. **Location: `poc/` in this repo.** Design and code stay together.
   The code can move to its own repo later if that becomes useful.
3. **Lab: [mestery/sonic-lab](https://github.com/mestery/sonic-lab)**
   is the authoritative source for the lab.
4. **UI stack (proposed).** A single static page using a graph library
   (e.g. Cytoscape.js or D3), served by the controller. No build step.

## Working Method: Executor and Reviewer Agents

Two AI agents build the POC on an integration branch, `poc-dev`, and
the human approves each milestone:

* The **executor** implements one task at a time on a feature branch
  from `poc-dev`, with tests, and opens a pull request into `poc-dev`.
* The **reviewer** reviews each pull request for correctness, tests,
  and consistency with this document and the model docs. It posts
  comments on the pull request, and merges it into `poc-dev` once it
  is ready.
* At the end of a milestone, the agents open a pull request from
  `poc-dev` into `main` and stop. The human merging it is the approval
  to start the next milestone.

A hook in `.claude/settings.json` blocks agents from merging or
pushing into `main`. This is needed because both agents act through
the human's GitHub account, so GitHub cannot tell them apart from the
human. The exact rules are in `CLAUDE.md`.

GitHub is the coordination medium. Tasks are GitHub issues, one per
unit of work, labeled by milestone. Pull requests carry the
conversation between the two agents. Everything is visible and
durable, and either agent can be restarted without losing context.

Shared conventions for both agents go in a `CLAUDE.md` at the repo
root:

* the role definitions above;
* testing rules (testing.md): every change has unit tests; integration
  tests for anything that touches the Driver;
* the definition of done for a task;
* the instruction that neither agent merges.

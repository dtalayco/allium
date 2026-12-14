<p align="center">
  <img src="doc/image/allium1.png" alt="Allium logo" width="220">
</p>

# Allium

Allium is an aspirational open source network controller. Initially,
it will focus on managing SONiC switches. The motivation and
philosophy are outlined in [the background
document](https://github.com/dtalayco/allium/blob/main/doc/background.md)
in the doc directory of this repo.

A proof of concept lives in [`poc/`](poc/README.md), and its README
has a quick start guide.

The project is in brainstorming mode, gathering data in
[virtual network notes](doc/model/virtual-networks.md) and
[use case identification and prioritization](doc/model/vn-use-cases.md).

## Overview

**The goal.** Given a physical network visible to the Allium
controller, users describe the networks they want: who may reach
whom, and with what service. Allium is built on a small core of
clean abstractions. An extensible driver model admits new devices,
protocols and telemetry from edge to core.

Allium turns the user's description into consistent configuration for
each device, verifying consistency. It monitors the network, giving
visibility and responding to changes and events.

**The thesis.** Each device in a network uses local information to
move data, but the network may exhibit emergent behavior from how
those decisions compose. Combining centralized visibility, ensuring
state consistency across devices in the network, and managing
distributed processing for network protocols is necessary for
optimizing network operations.

Allium's job is to establish state consistency across devices,
identify what can be found before traffic problems arise, and detect
and surface issues that cannot be foreseen.

**Where it's going.** The Virtual Network is the abstraction that
gives the controller its focus:

* [Virtual Networks: Brainstorming Notes](doc/model/virtual-networks.md):
  what a network is made of, how endpoints are identified and bound
  to it, how networks compose, and what can be verified.
* [Virtual Networks: Use Cases From Practice](doc/model/vn-use-cases.md):
  real deployments tested against those ideas. These include MRC over SRv6,
  enterprise function separation, and WiFi/Cellular mobility.

## History

### 0.3: Virtual networks and use cases. December 2026

Reviewed POC results towards developing the core concepts for
virtual networks. Identified candidate use cases for focus.

### 0.2: POC1. December 2026

The proof of concept ran from 2026-11-30 to 2026-12-09. A Go
controller was built in `poc/` against the
[mestery/sonic-lab](https://github.com/mestery/sonic-lab) fabric.
Milestones are denoted M0, M1, etc. A link heat map is rendered
through the web interface and an initial virtual network creation
tab is given.

<p align="center">
  <img src="doc/image/poc1.png" alt="POC screenshot" width="400">
</p>

The findings live in [doc/poc-notes/](doc/poc-notes/) (one note per
milestone, plus the matrix evidence), [verify/ledger.tsv](verify/ledger.tsv)
(the property ledger, with its red and green runs under `verify/`),
and the closed issues and merged pull requests. What the POC taught
the design is recorded in [doc/adr/](doc/adr/) and
[doc/proposals.md](doc/proposals.md).

### 0.1: Concept and Goals Started. November 2026

Allium began on 2026-11-16 as a design effort, starting with skeletons
in `doc/`.


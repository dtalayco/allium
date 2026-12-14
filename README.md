<p align="center">
  <img src="doc/image/allium1.png" alt="Allium logo" width="220">
</p>

# Allium

Allium is an aspirational open source network controller. Initially, it will focus on managing SONiC switches. The motivation and philosophy are outlined in [the background document](https://github.com/dtalayco/allium/blob/main/doc/background.md) in the doc directory of this repo.

The proof of concept lives in [`poc/`](poc/README.md), and its README
has the quick start.

## Overview

**The goal.** Users describe the networks they want: who may reach
whom, and with what service. Allium turns that description into
consistent configuration across every switch, and proves the result
holds as the network runs and fails. The aim is clean abstractions
with a small core that extends to new devices, protocols and
telemetry without changing.

**The thesis.** Every switch decides with local information, but the
network's behavior comes from how those decisions compose. A packet
is forwarded correctly only if every Device on its path agrees on the
tables, the meaning of each mark and the treatment of each queue.
Even when they agree, behavior can emerge that no single
configuration states: PFC deadlocks, ECMP polarization, a VLAN that
is reachable from every host although nothing said it should be (the
POC measured that one). Allium's job is to establish that
consistency, check what can be checked before traffic finds it, and
detect the rest. See [the background document](doc/background.md).

**Where it is going.** The Virtual Network is the abstraction that
gives the controller its focus:

* [Virtual Networks: Brainstorming Notes](doc/model/virtual-networks.md):
  what a network is made of, how endpoints are identified and bound
  to it, how networks compose, and what can be verified.
* [Virtual Networks: Use Cases From Practice](doc/model/vn-use-cases.md):
  real deployments tested against those ideas. The first is MRC over
  SRv6, the multipath RDMA transport in today's largest AI training
  clusters, where the NIC writes each packet's path into its
  destination address. It is a case where Allium could show the
  paths and check them before a job depends on them.

## History

### 0.2: POC1. December 2026

The proof of concept ran from 2026-11-30 to 2026-12-09. A Go
controller was built in `poc/` against the
[mestery/sonic-lab](https://github.com/mestery/sonic-lab) fabric, one
milestone at a time: M0 SONiC access, M1 device and link discovery,
M2 interface telemetry, M3 the link heat map, and M4 Virtual Networks
with preview, apply, delete and drift reporting. A VLAN reachability
matrix closed the run with measured evidence. M0 through M2 landed on
`main` by 2026-12-04. M3, M4 and the matrix ran on the `poc1`
integration branch, which merged into `main` on 2026-12-09 (PR #75)
and is now retired, kept for history.

The findings live in [doc/poc-notes/](doc/poc-notes/) (one note per
milestone, plus the matrix evidence), [verify/ledger.tsv](verify/ledger.tsv)
(the property ledger, with its red and green runs under `verify/`),
and the closed issues and merged pull requests. What the POC taught
the design is recorded in [doc/adr/](doc/adr/) and
[doc/proposals.md](doc/proposals.md).

### 0.1: Concept and Goals Started. November 2026

Allium began on 2026-11-16 as a design effort. The repo started with
doc skeletons, and `doc/background.md` grew the thesis, the
terminology and the goal: an open source network controller with
clean abstractions, focused first on SONiC switches. The design
documents in `doc/` remain the source of the project's direction.


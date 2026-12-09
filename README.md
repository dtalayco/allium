<p align="center">
  <img src="doc/image/allium1.png" alt="Allium logo" width="220">
</p>

# Allium

Allium is an aspirational open source network controller. Initially, it will focus on managing SONiC switches. The motivation and philosophy are outlined in [the background document](https://github.com/dtalayco/allium/blob/main/doc/background.md) in the doc directory of this repo.

A POC is in progress.

## History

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


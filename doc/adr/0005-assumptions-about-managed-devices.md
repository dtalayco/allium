# 0005: What Allium assumes about managed Devices

- Status: Accepted
- Date: 2026-12-07
- Deciders: plan approval 2026-12-07. The assumption record the POC
  already keeps (`doc/poc-notes/m0-sonic-access.md`, "Assumptions
  about managed switches") is the evidence. Drafted from #17.

## Context

#17 drafted the question as a whole: what must be true of a switch or
host before Allium can manage it? Every requirement Allium places on a
Device narrows which networks it can manage, and adds work for whoever
deploys it.

The POC never answered it as a whole, but it practiced the discipline.
`doc/poc-notes/m0-sonic-access.md` keeps a running table of
assumptions (A1–A8), each tagged **Standard**, **Lab only** or
**Agent**, with where it lives and what prod SONiC does. It names A2
(Redis reachable from the controller) as the assumption to retire.

## Decision

Allium's product claim is **level 2** of #17's ordering: a stock device
plus standard configuration any operator could apply, such as enabling
counter polling or exposing a management path, at admission or via ZTP.

- **Lab-only instrumentation is not part of the claim.** What
  `switch-init.sh` does for the lab (counter polling the image skips,
  a Redis forwarder) is recorded as Lab-only assumptions. It stays out
  of the product claim.
- **Agent-kind assumptions are the later path.** An Allium daemon on a
  Device (#61 for hosts, P-12 option 3 for switches) enters the table
  as an Agent-kind assumption when it rises. It is a connection
  implementation behind ADR-0003's interface, not a change to the
  claim.
- **The assumptions table is the running record.** Add a row whenever
  POC work relies on, or changes, something on a Device. Fewer
  assumptions is better, and retiring one (A2 first) narrows the
  claim.

## Consequences

- Admission can check the Standard assumptions where the platform
  allows, counters on and a management path reachable, and fail loudly
  where they do not hold.
- Every Driver that adds an assumption adds a table row. Drivers
  reference the table; they do not duplicate it.
- #17 closes: P-27 is added to `proposals.md` and decided here.
- requirements.md's device-access model builds on level 2. The
  "Allium Compliant Management Interface" (P-11) is the profile that
  retires A2, not a new assumption.

## Pointers

- #17 (the P-27 draft this decides), `doc/poc-notes/m0-sonic-access.md`
  (the assumptions table), `poc/lab/switch-init.sh` (the complete list
  of POC changes), P-11, P-12, P-24, #61
- `doc/adr/0003-driver-connection-interface.md` (the seam agent-kind
  assumptions plug into)
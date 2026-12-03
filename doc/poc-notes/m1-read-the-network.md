# M1: Read the Network

*Lessons from M1: issues #7, #18, #8, #9 and #10 (PRs #20, #21, #23,
#24, #26), 2026-12-02. Lab: the same 2-spine, 4-leaf sonic-lab as M0
(`make topo-up`).*

## Summary

M1 works end to end. The controller reads every switch, builds
Discovered State from LLDP and oper state, compares it with the
Intended topology from `topology.yml`, and serves the result over an
HTTP/JSON API:

* A fresh lab settles to no errors, inconsistencies or discrepancies
  within about 30 s, once LLDP is up.
* A flapped Link shows as `down` on the next pass, and clears on the
  first pass after it returns.
* A paused switch shows as unreachable within about 12 s, with 2 s
  polling.

These are the main lessons:

1. **LLDP alone is not enough. Combine it with oper state.** LLDP
   lags a link-down by about 110 s. Oper state follows within 0.1 s.
2. **A diff against intent hides some failures.** An unreachable
   switch causes no discrepancy, because its neighbors still report
   its Links. A useful report needs three things side by side:
   * Device errors;
   * LLDP inconsistencies;
   * discrepancies from intent.
3. **LLDP identity is not stable in the lab.** Chassis IDs are random
   MACs that change whenever the lab is recreated. The controller
   re-learns them on every pass.
4. **Timeouts set the pace.** One unreachable switch makes every pass
   take about 10 s. M2's 1–5 s counter polling will need its own
   structure.

## What was built

| Issue | Piece |
|---|---|
| #7 | SONiC Driver (`Interfaces`) over direct Redis; a minimal RESP2 client; the Driver conformance suite (`drivertest`) |
| #18 | `Neighbors` from `LLDP_ENTRY_TABLE`, resolved by chassis ID through a shared `ChassisMap` |
| #8 | `discovery`: Links from neighbor claims, with oper state, and the claims that disagree as inconsistencies |
| #9 | `intent`: `topology.yml` as Intended State, and `Compare` giving `down`, `missing`, `miswired` and `unexpected` |
| #10 | `poller` and `api`: a periodic pass published as an immutable snapshot, served at `/api/v1/{devices,links,diff}` |

Lab tests (`make lab-test`) cover each piece against the live lab:

* the conformance suite on every switch;
* neighbors against `topology.yml`;
* discovery;
* a flap through webmesh, both through `intent` directly and through
  the poller as the controller wires it.

## What worked

* **Direct Redis was quick to build on**, as M0 predicted. Every value
  M1 needs is in CONFIG_DB and APPL_DB. The RESP2 client is about 300
  lines with no dependencies. The human accepted the lab-only
  assumption A2 for the POC on #7. It is still the assumption to
  retire (see P-11 below).
* **One Driver contract, checked by one suite.** `drivertest` runs
  the same checks on the fake and SONiC Drivers:
  * sorting;
  * `ErrClosed`;
  * done contexts;
  * `ErrUnreachable`;
  * concurrency;
  * methods not implemented yet, which return `errors.ErrUnsupported`.

  This caught real differences early: a timeout reported as the
  caller's deadline, and a SELECT error treated as unreachable. Unit
  tests against recorded switch data (`testdata/*.json`) kept most
  work lab-free.
* **Treating a neighbor report as a claim.** Discovery treats each
  LLDP entry as one end's claim about a Link:
  * mutual claims make a Link;
  * a one-sided claim makes a Link with a flag;
  * every other claim is reported as an inconsistency, and its kind
    says why.

  The kinds turned out to be a useful signal in their own right:
  * `stale` shows a recent flap;
  * `one-sided` shows a switch that is booting or unreachable;
  * `unknown-device` with a chassis ID shows that the chassis map is
    stale.
* **Oper state overrides LLDP.** An oper-down end means no Link, even
  while LLDP still lists the neighbor. That turns a two-minute lag
  into one pass.
* **Snapshots.** A pass builds a new Topology and swaps it in whole.
  The model's "a Topology only grows; build a new one each pass"
  design fit this directly, and API responses never mix passes.

## What needs care

### Unreachable switches

A Device that can't be read is still visible through its neighbors'
LLDP. Discovery keeps its Links as `one-sided`, so they don't vanish
from the heat map, and `intent.Compare` sees nothing missing. The
only evidence is the Device's error and the `one-sided` reports.
That's why `/diff` carries all three kinds of problem.

The same applies to any check that compares against intent: "no
discrepancy" means "nothing contradicts intent". It does not mean
"everything was observed".

### Chassis identity

* Switch MACs, and so LLDP chassis IDs, change each time the lab is
  recreated. `lldp_rem_sys_name` is a random container hostname, so
  it can't be used either (M0, section 4).
* The Driver interface doesn't expose reconnects, so the controller
  re-learns every chassis ID on every pass. That's one extra HGETALL
  per switch per pass, read in parallel.
* Between a switch being recreated and the next re-learn, the map is
  stale. Discovery handles this case: x names y, and y names an
  unidentified Device on x's port. It keeps the Link as one-sided,
  and the `unknown-device` report carries the new chassis ID.

### Remote port names

The remote Interface name comes from `lldp_rem_port_desc`. SONiC sets
that to the port name only while no description is configured.
`lldp_rem_port_id` is the alias (`fortyGigE0/4`). A configured
description would produce a wrong name. #22 tracks resolving the
alias through the remote switch's `PORT|<name>` `alias` instead. The
lab configures no descriptions, so M1 does not need it. This is
assumption A7 below.

### Pass timing

* Each Driver call has a 5 s timeout. While a switch is unreachable,
  a pass waits it out twice: once for the chassis read, then once for
  the Interface read. So the pass takes about 10 s.
* Passes never overlap, so every switch's data is held back that
  long, not just the unreachable one's.
* When a pass overruns, `time.Ticker` already holds a tick, so with
  `-poll 5s` the controller polls back to back at about 10 s per
  pass.

That is acceptable for topology. For M2's counter polling at 1–5 s,
it is not. Counters should get their own loop, or passes should be
per Device, so that one slow switch doesn't stall the rest.

### Hosts and host Links

Hosts don't run LLDP, so host Links are never discovered, and
`Compare` skips any Link with an end on an unmanaged Device. But the
switch end's oper state is known. A host Link whose switch port is
oper down could be reported as `down`, and the heat map (M3) will draw
host Links. This is a small extension to `Compare`, left for M3.

### Transients

LLDP comes up about 30 s after a switch boots and after a link comes
up. Both produce `one-sided` reports for that long. This is normal,
and the API doc says so.

One transient is predicted but not yet observed. A Link down long
enough for LLDP to age out (about 2 min) should read `missing` for
about 30 s after it returns: both ends are up, with no LLDP yet. The
lab tests flap for a few seconds only, so LLDP survives. This should
be checked in M3, before adding a kind such as `pending` for "both
ends up, no LLDP yet".

## Measured timings

| Event | Seen by the controller |
|---|---|
| Lab boot to clean `/diff` | about 30 s after the switches are up (LLDP start) |
| Link down via webmesh | `down` on the next pass. Oper state changes within 0.1 s. |
| LLDP entry after link down | lingers about 110 s (`stale` while it does) |
| Link up via webmesh, short flap | clean on the next pass (LLDP survived) |
| Link up after LLDP aged out | LLDP returns after about 30 s (M0) |
| Switch paused | error after about 12 s, with 2 s polling |
| Switch resumed | clean on the next pass |

## Assumptions added

Two assumptions are added to the table in `m0-sonic-access.md`:

| # | Assumption | Kind |
|---|---|---|
| A6 | The switch MAC (`DEVICE_METADATA\|localhost` `mac`) equals its LLDP chassis ID, so the chassis ID can be read before LLDP starts | Standard |
| A7 | A neighbor's `lldp_rem_port_desc` is its port name: no Interface descriptions are configured | Lab only, until #22 |

## Proposals informed

* **P-08 (Intended vs. discovered authority).** M1 confirms that the
  three layers should be kept separate.
  * Discovered State on its own has gaps, as with an unreachable
    switch or host Links.
  * Intended State on its own can't tell `down` from `missing`
    without Operational State.
  * The comparison needs a fourth input, not in the model yet: what
    could not be observed. That is Device errors and inconsistencies.
* **P-11 (Southbound).** Direct Redis covered all of M1 with a small
  client, and it remains lab-only (A2). The parts of SONiC's schema
  M1 relies on are small:
  * `PORT`;
  * `PORT_TABLE`;
  * `LLDP_ENTRY_TABLE`;
  * `LLDP_LOC_CHASSIS`;
  * `DEVICE_METADATA`.

  That is a short list to check against gNMI/OpenConfig coverage
  later.
* **P-12 (Driver packaging).** A Driver contract with a conformance
  suite proved cheap and useful. The out-of-process gRPC contract in
  the P-12 leaning should come with such a suite. That includes the
  error kinds (unreachable, closed, unsupported), which callers need
  to tell apart.
* **P-13 (Device identity).** Chassis MAC is not a stable identity in
  a lab where switches are recreated. The POC names Devices by
  operator-given name (`-switches leaf1=...`) and binds a hardware
  identity to that name at run time, by re-learning chassis IDs. That
  supports the P-13 leaning (an operator name bound to a hardware
  identity, which can be rebound). It also shows that the binding
  needs re-checking continuously, not only at admission.
* **P-15 (Telemetry).** The pass-timing finding above applies to any
  polling design: one slow Device must not stall the others' samples.
* **P-16 (Northbound API).** The POC API is plain REST, with a
  `seq` and `polled_at` on every response so that clients can tell
  passes apart. The P-16 leaning includes watch streams, and the M3
  heat map will want one. Every response being one consistent
  snapshot was easy to provide and worth keeping.
* **P-17 (Language).** Go fitted the work. The standard library
  covered HTTP, JSON and concurrency, and the only dependency is a
  YAML parser.
* **P-22 (Capability schema).** The Driver needed only a small, fixed
  set of Interface attributes for M1:
  * admin state;
  * oper state;
  * speed;
  * LLDP neighbors.

  The conformance suite's `Unsupported` list shows which methods a
  Driver can't provide yet. That is a small first version of "can
  this Driver report what a check needs", and it fits the P-22
  leaning of a schema that starts minimal and grows from need. M2's
  counters will be the next data point.
* **P-27 draft (#17).** A6 and A7 above. A6 is benign. A7 shows how
  an LLDP field's meaning can depend on unrelated configuration.

## Suggestions for the model

* **Discovered Links need evidence, not only existence.** A Link in
  Discovered State can be confirmed by both ends, or claimed by one.
  Claims that didn't become Links are worth keeping too. The model
  (composition.md, "Links and the Network") treats `link` as a
  symmetric map. Discovery observes it one end at a time, and the
  asymmetries are the useful signal. Discovered State could carry the
  claims, or a confidence per Link, next to the `link` map.
* **Some Links are not discoverable.** Host Links can be intended
  and operational, yet never discovered by LLDP. "Discoverable by
  LLDP" could be an attribute of a Link or of its ends. This follows
  from which Devices are managed and what they run.
* **Operational State qualifies Links.** In M1, oper state decides
  whether a Link exists in Discovered State. The heat map should draw
  Intended ∪ Discovered, colored by oper state, rather than
  Discovered alone, which drops oper-down Links.
* **Observation gaps are State.** "Device x could not be read in this
  pass" is neither Intended, Discovered nor Operational, but every
  comparison depends on it. The model's open question on time and
  transients (composition.md) covers part of this.

## Carried forward

* #22: resolve remote port names through aliases.
* M2 (#19, #14): counters. Use a polling structure that one slow
  switch can't stall.
* M3: check the predicted `missing` transient after a long flap, and
  report host Links whose switch end is down.

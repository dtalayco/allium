# M2: Telemetry

*Lessons from M2: issues #19, #14, #29, #30, #31 and #32 (PRs #28,
#34, #36, #38, #40), 2026-12-03. Lab: the same 2-spine, 4-leaf
sonic-lab, with one host per leaf (`make topo-up`).*

## Summary

M2 works end to end:

* The controller reads every switch's port counters once a second,
  each switch on its own loop, and keeps 5 minutes of samples per
  Interface.
* It computes rates per Interface, and per Link in each direction
  with utilization.
* The API serves the rates in `/links` and `/devices/{name}`, and
  each Interface's history with the rates as of each sample. It
  streams the topology after each pass, and Link rates every second,
  as server-sent events.

On the lab, with pings from host1 to host4 (1400 bytes every 10 ms):

* The Links on the ping path carry about 960 kb/s each way. Both ends
  of a Link agree to within 0.25%.
* Idle Links carry under 200 b/s (LLDP, BGP).
* On `curl -N .../events`, a Link set down shows as `down` in the
  next `topology` event, about 3 s later. Pings show in the next
  `rates` event, and reach their full rate once the 5 s window has
  filled.

These are the main lessons:

1. **SONiC counters have no timestamp.** A sample's time is when the
   controller read it, and the values can be up to one refresh period
   (1 s) old. Rates over a single interval jump between 0 and 2×, so
   rates are computed over a window.
2. **Two ends, two views.** Each direction of a Link is counted by
   both ends. They agree on the lab, and keeping both views makes a
   difference between them visible. That is the start of the M5 link
   contract check.
3. **Events carry state, not deltas.** Every event is the whole
   current state of its type, so a slow client can be given only the
   latest one. That kept the event stream simple, with no queue per
   client.
4. **Staleness is part of the answer.** Every rate has to say whether
   its inputs are current. A stuck read is not yet detected until it
   times out.

## What was built

| Issue | Piece |
|---|---|
| #19 | SONiC Driver `Counters`: octets, packets (unicast + non-unicast), errors and discards per port, from COUNTERS_DB |
| #14 | Fake Driver counter resets, per Interface and per Device |
| #29 | `telemetry.Collector`: one read loop per Device, a ring of samples per Interface, and a per-Device stale status |
| #30 | `WindowRates` and `LinkRates`: rates over a window, robust to missed refreshes and resets, with utilization per direction and end |
| #31 | API: rates in `/links` and `/devices/{name}`, a history endpoint with `since`, and `rates_at` |
| #32 | API: `GET /api/v1/events`, server-sent `topology` and `rates` events, coalesced for slow clients |

Lab tests (`make lab-test`) now run with pings from the first host to
the last:

* `TestLabCounters` and `TestLabCollector` check the samples;
* `TestLabRates` checks rates on the ping path and on idle Links, and
  that both ends of a Link agree.

## What worked

* **Separate loops, as the M1 notes asked.** Counters are read per
  Device, apart from the topology pass. A paused switch makes only
  its own samples stale, within one 5 s read timeout. The other
  switches and the topology pass carry on.
* **Raw samples, rates on demand.** The Collector keeps raw counter
  values and computes rates when asked. History, Interface rates,
  Link rates and the per-sample series all come from one function
  (`WindowRates`). A randomized test checks that the fast series
  (`SeriesRates`) gives the same results as `WindowRates`.
* **The fake Driver with a fake clock.** Every timing case was tested
  without the lab, each with an exact expected rate:
  * steady traffic;
  * bursts;
  * a missed refresh at either end of the window;
  * resets;
  * stale Devices;
  * down Links.
* **Server-sent events.** SSE needs nothing beyond the standard
  library. `curl -N` and a browser's `EventSource` both read it. A
  client that can't keep up gets only the latest event of each type,
  so publishing never waits for it.

## What needs care

### Counter timing

* SONiC refreshes COUNTERS_DB once per polling interval (1 s in the
  lab, assumption A1) and records no time. A read can land just
  before or just after a refresh.
* Two samples 1 s apart can therefore span zero or two refreshes. The
  same pings measured 55 KB/s over a 3 s window right after they
  started, and 121 KB/s over 5 s later (#29).
* `WindowRates` computes over 5 s. Each end of the window moves back
  to the first sample with the same values, by up to 1.5 s, so that
  a read that saw no refresh doesn't skew the rate (#30). Over longer
  idle stretches the samples are kept, so sparse traffic such as LLDP
  is averaged over the whole window.
* `telemetry.RefreshPeriod` hard-codes A1's 1 s. Standard SONiC uses
  1 to 10 s. The refresh period should come from the Driver, per
  Device. The rate code must use it, not the poll interval, to tell a
  missed refresh from idle traffic.

### Resets

* A sample lower than the one before, in any counter, is a reset:
  a port recreated, a counter wrap, or a Device restart. The rate
  window never spans one, so right after a reset there is no rate,
  rather than a negative or huge one.
* **`sonic-clear counters` doesn't reset COUNTERS_DB.** In the lab,
  the raw counter stayed at 72822 while `show interfaces counters`
  read 0. `sonic-clear` keeps a snapshot and subtracts it for display
  (#28). So an operator clearing counters doesn't disturb the
  controller. This is assumption A8 below.

### Staleness

* A Device whose latest read failed is **stale**. Its Interfaces have
  no rates, and its history stops at the last good sample. The API
  shows this as `counters.stale` on the Device.
* **A stuck read isn't stale yet.** Until a read times out (5 s), the
  Collector still serves rates from the last samples. A client can
  see this, because a rate's `to` falls behind `rates_at`. A fix would
  be to mark a Device stale once its last sample is more than a few
  intervals old.
* The topology pass and the counter loop fail separately, so
  `reachable` and `counters.stale` can disagree for a few seconds.
  The API doc says so.
* The Drivers are shared, and the SONiC Driver serializes requests on
  one Redis connection per switch. A counter read can wait behind a
  topology read on the same switch. That costs milliseconds on a
  healthy switch.

### Lab counters

* `docker-sonic-vs` counts every frame as unicast, so the
  non-unicast counters are always 0. Packets include both, so rates
  are right on hardware too, but the lab can't test that split.
* `ping -i 0.01` sends about 83 packets a second in the lab, not 100.
  The tests check lower bounds only.

### Times

* Samples were first stamped in local time, so `time` and
  `last_sample` carried the host's offset. A client passing a
  sample's `time` back as `since` got a 400 in a positive-offset zone,
  because `+` decodes as a space. Every time is now stamped in UTC,
  and `api.md` says to URL-encode `since` (#40).
* `polled_at` (the topology pass) and `rates_at` (when rates were
  computed) are separate fields. Rates are computed at request time,
  so they are newer than the pass they are served with.

### Memory and history

* The ring holds a fixed number of samples (`History / Interval + 1`,
  301 by default), not a fixed time span. If reads run slow, it spans
  more than `-history`. Sample times show this.
* Interfaces that stop appearing keep their old samples until they
  are overwritten. Port recreation, such as breakout, would need
  pruning.

### Event stream

* Each client holds at most one pending event per type, and a newer
  one replaces it. Event `id`s go up by one per published event, so a
  gap shows the client how many were coalesced.
* A client whose connection stays full for 10 s is disconnected, and
  an idle stream gets a keepalive comment every 15 s.
* When the server's `Run` stops, every stream ends, so that
  `http.Server.Shutdown` isn't held up. The hub then stays closed. A
  browser `EventSource` that reconnects during shutdown gets a stream
  that ends at once, and retries about every 3 s until the process
  exits. That is harmless now, but would matter if the API server
  were ever restarted in-process.

## Measured timings and rates

| Event | Seen by the controller |
|---|---|
| Ping traffic, host1 → host4 | about 960 kb/s (120 KB/s) each way on the path |
| Both ends of a busy Link | agree to within 0.25% (0.05% in `TestLabRates`) |
| Idle Link | under 200 b/s |
| Pings start | first `rates` event, then full rate once the 5 s window has filled |
| Link down via webmesh | `down` in the next `topology` event (about 3 s with 5 s passes) |
| Link up | clean in the next `topology` event |
| Switch paused | counters `stale`, and no rates, after the 5 s read timeout |

## Assumptions added

One assumption is added to the table in `m0-sonic-access.md`:

| # | Assumption | Kind |
|---|---|---|
| A8 | COUNTERS_DB counters only go up, except when a port is recreated, a counter wraps or the switch restarts. `sonic-clear counters` doesn't touch them. | Standard |

A1 (counter polling on, every 1 s) is now relied on in one more
place: `telemetry.RefreshPeriod`. See "Counter timing" above.

## Proposals informed

* **P-11 (Southbound).** M2 adds `COUNTERS_PORT_NAME_MAP` and
  `COUNTERS:<oid>` to the list of SONiC tables the POC reads. Both
  are SONiC internals. gNMI streaming telemetry stamps each update
  with a time, which would remove the timing problem above. That is a
  point in gNMI's favor.
* **P-15 (Telemetry).** Some findings for any counter pipeline:
  * Counter sources need a timestamp, or a known refresh period.
    Without one, rates have to be computed over a window.
  * A reset must give no rate, not a wrong one.
  * Every rate should say whether its inputs are current.
  * Keeping raw samples and computing rates on demand kept the code
    simple. A Prometheus-style store does the same (`rate()` over
    raw counters), which fits the P-15 leaning.
* **P-16 (Northbound API).** The watch stream sends state, not
  deltas. That was enough for the heat map's needs and let slow
  clients be coalesced. A Kubernetes-style watch (deltas with a
  resource version) needs a replay buffer, and clients that fall
  behind must re-list. The POC shows that full-state events are
  enough at small scale. The design should decide between the two by
  resource size.
* **P-22 (Capability schema).** A Driver needs to report its
  Device's counter refresh period, along with which counters it has.
  On `docker-sonic-vs`, the non-unicast counters exist but are
  always 0. A capability schema may need to say "present but not
  meaningful".
* **P-27 draft (#17).** A1 and A8. A1's refresh period varies on
  standard SONiC (1 to 10 s). It's not an assumption the controller
  can hard-code.

## Suggestions for the model

* **A Link's direction has two observations.** a→b is counted as a's
  out and b's in. These are two measurements of one quantity, and
  they should agree within the window. A persistent difference means
  loss on the Link or a counting fault. That is a checkable property
  of a Link, and the M5 link contract check (S-2) can build on it.
  The model could treat it as one.
* **Rates are derived, with an as-of time.** The model has
  `dyn_d(t)` for state that changes on its own. Counter samples are
  observations of it at a time, and rates are derived from a window
  of them. Telemetry State could carry both the time of the
  observation and the time it is as of, which differ by up to one
  refresh period.
* **Freshness is State.** M1 found that "Device x could not be read"
  is state every comparison depends on. M2 adds "Device x's last good
  read was at t". Every derived value should carry its freshness.

## Carried forward

* A stuck counter read should make a Device stale before the read
  times out.
* The counter refresh period should come from the Driver (P-22).
* Pruning of Interfaces that disappear, before ports can be
  recreated.
* #22 (from M1): resolve remote port names through aliases.
* M3: the heat map uses the event stream. It decides which end's view
  to color by. A host Link has only the switch end's view.

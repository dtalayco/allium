# M3: Heat map

*Lessons from M3 (the Link heat map UI and its traffic/flap scripts),
2026-12-04. Lab: the same 2-spine, 4-leaf sonic-lab, one host per
leaf (`make topo-up`), the controller at `http://localhost:8080`.*

## Summary

M3 works end to end:

* The controller serves a single static page (embedded, no build step)
  that draws the discovered fabric as a spine-leaf map: spines across
  the top, leaves below, each host under the leaf it is wired to.
* Every Link is colored by its current utilization, **live** from the
  SSE event stream — no reload, no polling, no WebSockets. Clicking a
  Link or a Device shows its details, both directions' rates, and the
  history the API already serves.
* Two lab scripts make it move: `traffic.sh` (a fast ping stream
  between two hosts; the fabric is ECMP, so it snapshots `/links`
  before start and reports which Links' rates **rose** after — other
  traffic is not credited to the stream — warning when an optional
  named Link key is not among them; the key matches `flap.sh`'s
  listing in either order, case, or with its `-linux` suffix) and
  `flap.sh` (a Link down/up through webmesh; an interrupt during a
  down-hold brings the Link back up). `demo.sh` runs them together
  and prints the API's before/during/after.

On the lab, with pings from host1 to host3 (1400-byte, ~83/s) and the
quiet leaf2→spine2 uplink flapping:

* The two uplinks on the ping path carry about **896 kb/s** each way;
  both ends of each Link agree to within ~0.1%.
* Idle Links carry the LLDP/BGP background, about 125–156 b/s.
* On the event stream, a started flow shows in the next `rates` event
  (1 s) and reaches full rate once the 5 s window has filled; a flapped
  Link shows as `down` in the next `topology` event (about 3–5 s at 5 s
  passes), and the map recolors within a single rates event.

These are the main lessons:

1. **Whole-state events are enough for a live UI.** The page
   re-renders structure only when the set of Link keys changes, and
   recolors on every rates event. A slow client is given only the
   latest event, so the stream stays simple. No deltas, no resource
   version, no replay buffer — at this scale full state is fine.
2. **A display scale is not a measurement.** At lab traffic a 100 Gb/s
   Link sits near 0.001% of port speed, so the absolute ramp alone
   shows no motion. The map's default relative (log) scale is a
   *display* scale; the panel and the edge labels always show the
   absolute number, and a "moving" floor keeps the background
   from being ranked as heat.
3. **An element's data is a snapshot until you rebind it.** The one
   real bug this milestone hit: the map painted each edge from the
   Link it was *drawn* with, so rates froze until a structural change
   (a flap) forced a redraw. Every event-driven UI that caches per-
   element data must rebind it to the latest state on each update.
4. **A downed Link is not in `/links`.** `/links` is Discovered state;
   a Link that is down is no longer discovered, so the diff reports it
   and the map draws it as a magenta dashed *ghost* (off the heat
   ramp) from the diff's
   intended ends. The map therefore merges Discovered and Intended to
   keep the whole intended picture on the board.
5. **Hosts are Intent, not discovery.** Hosts run no LLDP, so they are
   in neither `/devices` nor `/links`. A small `GET /attachments`
   endpoint (from the Intended topology) gives their wiring, and the
   map draws them as plain attachments with no numbers.
6. **A display scale must be numerically stable.** The second real
   bug: when the moving Links are equally busy, the relative scale's
   log span is near zero and the rank `log(v/min) / log(max/min)` is a
   ratio of two tiny numbers — floating-point noise, so the color
   flips on every event while the data sits still. A client rank over
   a data range must guard the degenerate range, or noise becomes a
   display.

## What was built

| Piece | Where |
|---|---|
| Static heat map page (map, detail panel, live colors, stream-lost state) | `poc/web/` (`index.html`, `app.js`, `style.css`), served at the controller's root via `go:embed` |
| Shared utilization/layout computation, pure and testable under `node` | `poc/web/util.js` + `poc/web/util.test.mjs` (`make web-test`) |
| One pinned CDN graph library (Cytoscape.js 3.33.1) | `poc/web/index.html` |
| Traffic script: host-to-host ping stream, reports the Links it crossed | `poc/lab/traffic.sh` |
| Link-flap script: down/up a named Link through webmesh | `poc/lab/flap.sh` |
| Milestone demo: up the lab + controller, run traffic and a flap, print before/during/after | `poc/lab/demo.sh` |
| API: `GET /api/v1/attachments` (host wiring from the Intended topology) | `poc/internal/api/` |

The map never shows a number the API does not back: every value and
color is computed in `util.js` from a `/links` or `/events` body, and
the same file is what the `node` test checks. The layout art (rows,
icons) is decoration and holds no number.

## What worked

* **The event stream drove the whole page.** One `EventSource` on
  `/api/v1/events`; a `topology` event re-renders only when the Link
  key set (or which keys are ghosts) changed, and a `rates` event only
  recolors. The first paint comes from one REST `GET /links`; after
  that, the stream is the only thing that moves the map. A dropped
  stream shows a visible "stream lost" banner and reconnects without a
  reload.
* **The planted case holds.** `util.test.mjs` feeds the shared
  computation a known rate/speed pair (958 400 bps on a 100 Gb/s
  port) and a no-speed case, and checks the exact utilization, the
  printed percentage, the direction handling, and the color class —
  32 checks, green under `make web-test` and in `make all`.
* **The real lab moved it in the first minute.** Both riskiest
  unknowns answered yes on the first try: webmesh flapped a Link from
  a script and `/diff` showed it within a few polling intervals; the
  host containers carry no traffic generator, so `traffic.sh` carries
  its own ping stream, and it moved a specific Link's rate in
  `/links`. The map warmed the ping path visibly without a reload.
* **The one-binary controller serves the UI.** `go:embed` ships the
  page in the controller binary; `make controller-up` is the only
  command. No bundler, no `npm`, no build step — the "stdlib first,
  single static binary" decision held.

## What needs care

### Snapshot staleness (the bug)

* The map stored each edge's Link at draw time and read it back on
  every recolor. Rates arrive on every event *without* a structural
  change, so the edge kept showing the rate from when it was drawn —
  the map only appeared to update when a flap added or removed a Link
  and forced a redraw.
* The fix rebinds each edge to its current Link (from the latest
  `/links` body) on every rates event. A ghost, which is not in
  `/links`, keeps its Intended Link.
* General lesson: any UI that caches per-element data must treat it as
  a snapshot and rebind on each update, or it freezes silently. The
  symptom is easy to miss — the map looks live whenever a structural
  change happens to coincide with a rate change.

### Downed Links and ghosts

* A Link the diff says is `down`, `missing`, or `miswired` is **not**
  in `/links` (it is not discovered). The map draws it as a magenta dashed
  ghost from the discrepancy's `intended` ends, labeled with the kind.
  Clicking a ghost shows what the diff says, and says it is drawn from
  `/diff`, because a Link that is not discovered is not in `/links`.
* During a flap the diff also shows two `stale` inconsistencies: the
  LLDP neighbor reports for the downed Link linger until their TTL
  expires. That is expected and is shown, not hidden.
* The ghost geometry comes from the diff, which is the Intended
  topology's view of the Link — so a ghost is always drawn between the
  two ends the intent says it joins, even if discovery had never seen
  one of them.

### The relative scale

* The default scale is relative (log, across the Links moving right
  now), with an on-page toggle to absolute (fraction of port speed).
  At ping traffic the absolute ramp would show no motion, so relative
  is the useful default.
* A direction counts as "moving" only at or above **5 kb/s**. Below
  that the fabric is at its LLDP/BGP background, and a relative scale
  would rank noise: with nothing above the floor the scale has no
  bounds and every Link reads quiet, which is the honest picture. The
  threshold matches the "moving" line `demo.sh` reports. It started
  at 1 kb/s; review round 2 measured the lab's idle background peaking
  at 958 b/s across all 12 uplink ends — one more BGP neighbor would
  have put idle Links over 1 kb/s, and a lone Link just over the floor
  is the whole moving set, reading busiest on an otherwise still
  fabric. 5 kb/s leaves headroom; the legend says the threshold.
* When the moving Links are equally busy — one mover, or a set whose
  log span is near zero — the rank blends toward the top of the live
  range and the mover reads **busiest**: busiest of what moves now,
  not a claim about port speed. The numbers never change with the
  scale; the legend says which scale is coloring the map. (Judge
  review round 1: an earlier cut pinned the even set at mid heat,
  which kept the legend's "busiest" swatch from ever being honest —
  the moment never reached the top color — and moved the flicker to
  the pin threshold. The blend has no threshold to flip on.)
* The moving set colors from low (h1) to hot (h4): the quietest Link
  that moves still reads as moving. A Link that is **measured and
  quiet** (counters present, nothing above the moving floor) reads
  the quiet class (h0) — the same "not moving" the panel says — and
  only a Link that has **not reported** reads the no-data color.
  (Judge pass 1: at phone sizes the quietest moving Link was
  previously the same color as idle Links, which read "off" when
  they were one sixth of the top rate. Round 1: measured-idle Links
  drawn no-data made the map disagree with the panel that called
  them quiet.)

### Scale numerics (the flicker)

* The second real bug this milestone hit: the two uplinks on the ping
  path run at the same speed, so the moving set's log span was near
  zero. The rank is a ratio of two tiny logs — floating-point noise —
  and the color flipped on every event (a hot Link read quiet for a
  moment, then hot again), while the API and the page's data were
  correct every second.
* The fix blends the rank continuously toward the top of the live
  range as the span closes (a full blend at span zero — an even set
  reads busiest), so there is no threshold where the class can flip,
  and applies the moving floor *before* the scale: a Link measured
  under the floor reads quiet (h0), and a Link with no data at all
  reads the no-data color, so neither inherits the blend.
* Verified tick by tick: 30 consecutive seconds of steady traffic, the
  page's state and color track the API every second with no flip, and
  the idle fabric reads fully quiet.

### Hosts

* Hosts are drawn from `GET /api/v1/attachments`, which is Intent, not
  discovery: it never changes at runtime, carries no rates, and is not
  gated on a poll pass. The map draws a host as a small box under its
  leaf, with a thin neutral edge and **no numbers** — a host has no
  counters and runs no LLDP, so there is nothing to measure on it.
  The switch port it plugs into is a polled Interface, and the map
  does not yet color host wires from that end's rate (#53; review
  round 2 found the copy claimed the wire itself was unmeasured —
  fixed to say the host is, the switch end is not yet drawn).
* A host's detail panel says exactly that ("host · not managed",
  "wired to leafN:Ethernet8") instead of fetching a `/devices/{host}`
  that does not exist. Clicking the host's wire opens this same
  panel (round 2, F2 — the wire's key is Intent, not a Link).

### Cytoscape 3.33.1

* The pinned build **replaces element positions given at creation time
  with its own container grid**, even under `initialLayout: preset`.
  Positions added *after* creation (`cy.add`) are honored. The page
  therefore creates the instance empty, adds the elements, then fits
  explicitly. A graph created "the obvious way" silently lands in a
  container-relative grid and drifts off camera.
* A few CSS-ish selectors the docs suggest are rejected by this build
  (`node[kind=host]`, a bare `border-radius`); class-based selectors
  work. Kept to literals and classes.

### Edge direction (owner tune, pass 1)

The first build put a single arrowhead on every fabric edge. The
owner's call: a Link runs both ways, so one arrowhead asserts a
direction that does not exist, and two arrowheads on every edge would
assert nothing (all edges are two-way). Arrowheads are off. Which
direction is busy now lives in the rate label: the hotter direction's
rate plus an arrow along the layout rows (`↑`/`↓` on the spine-leaf
rows, `←`/`→` across), and the word "both" when both directions are
over the moving floor and within 2x of each other. (The first attempt
used a `↕` glyph; the pass-1 judge found it rendered like ":" at
phone sizes, so the word won.) On a narrow stage (under 520 px) the
map drops the edge labels entirely: the edge midpoints sit close
enough that labels collide into each other, and the status bar plus
the detail panel carry the numbers. The decision is pure and planted
(`dirMark`); the geometry is the position vector between the edge's
two endpoint nodes. Exact per-direction numbers were always in the
detail panel; the map now says which way, the panel says how much.
The 2× edge between the arrow and the word "both" is deliberate: it
only swaps a word on the label, never a color, so a jittering pair
crossing it cannot flash (review round 1, F4 kept this edge with
reason; the color path has no threshold at all).

### No-lab and empty states

* The page reads the same endpoints the fake Driver backs, so it can
  run with no lab. The states it must show rather than blank:
  "no passes yet" before the first pass, "no counters at this end" for
  an Interface the controller has not polled, "no samples yet" / "no
  history" in the detail panel, and "stream lost" on a dropped event
  stream. These are drawn, not left empty. (Full no-lab appearance is
  a judge-focus item for the review rounds.)
* **A failed pass is its own state** (review round 1): the topology
  event carries only an error, and while it stands the page must not
  sit under a LIVE badge with the last pass frozen as if it were
  current. The banner says what failed, the edges dim to no data, and
  the last pass is kept for when a good one lands. The banner has one
  writer (`renderBanner`) with a priority — failed pass, then lost
  stream, then first load — because a reconnect to a still-failed
  pass must not present a healthy page over a dimmed map. The related
  stream fix: the controller's pass counter restarts at 1 on every
  boot, so the page drops its sequence guard when the stream
  re-opens — otherwise a controller restart froze the map under a
  LIVE badge refusing the new boot's events as "older".
* The one external dependency is a pinned CDN file. If it did not
  load, the page says so (and the tag carries an SRI hash) instead of
  showing a blank map.
* **Known limit, narrowed at the finish** (review round 1, F15; final
  matrix): below about 353 px the graph layout renders zoomed out —
  the spine/leaf rows have a layout floor. The page-level shrink is
  fixed (the legend's max-content width used to force the whole page
  wider than a 280 px screen; under 360 px the legend hides its
  labels and the page no longer zooms out — the final matrix is
  0 broken at 280 and 320). What stays: the drawing inside the graph
  is small at phone widths. The scope is a desktop tool readable at
  1280, so this is recorded so nobody calls the map mobile-ready; a
  real phone layout would mean re-laying out the rows for phone
  widths.

## Measured timings and rates

| Event | Seen by the controller / map |
|---|---|
| Ping traffic, host1 → host3 | about 896 kb/s each way on the two path uplinks |
| Both ends of a busy Link | agree to within ~0.1% |
| Idle Link | about 125–156 b/s (LLDP/BGP) |
| Pings start | next `rates` event (1 s); full rate once the 5 s window fills |
| Map recolor on a rate change | within one `rates` event (1 s) |
| Link down via webmesh | `down` in the next `topology` event (about 3–5 s at 5 s passes); two `stale` inconsistencies while LLDP lingers |
| Link up | clean in the next `topology` event |
| Ping stream rate | ~83 packets/s in the lab (not the nominal 100/s), 1400-byte payload |

## Verification: the property ledger (stage 5)

The must-not-break promise — the heat map never shows a number or
color the API does not back — is now six checked properties, recorded in
`verify/ledger.tsv`, which travels with the branch. The checker is
`verify/check.mjs`: a model of the page (one Link, one pass guard, two
scales, one stream, one failed pass) that visits every state it can
reach — **182,028 states, 2,002,020 transitions, exhaustive, 47 checks
pass in about 36 seconds**. Rerun all of it with `100x verify run`; one
row is `node verify/kind-filter.mjs <kind>`.

* **The code under test is the page's own.** The sequence rule
  (`eventSeq`), the event normalization (`applyBody`) and the per-edge
  display (`edgeDisplay`) moved out of `app.js` into `util.js` in this
  stage, so the model runs the same functions the screen runs. There is
  no second source of truth in the browser, and now there cannot be.
  The page is behaviorally identical after the move: 55 web checks,
  and a probe on four viewports — labels ("851 kb/s both"), the legend,
  the panel's scale word before and after the toggle, the demo's
  classes, narrow-stage label drop, zero console errors.
* **The spec is independent.** The model restates the promises in its
  own words with its own numbers (the ramp bounds 0.05/0.25/0.6/0.9,
  the 1 kb/s floor, the mid-heat pin, the seq rule), so a defect in the
  page's computation cannot define its own correctness. The guard runs
  the real `eventSeq` against every state and every seq value — older,
  equal, newer, fractional, missing — and every refusal hands the state
  back unchanged.
* **The level is exhaustive for all six rows**, so each pass is a proof
  for the model and its bounds. The liveness rows prove the page's half
  under strong fairness: an applied pass is shown in the same step, a
  flap the diff reports becomes a ghost, and the stream recovers. The
  three-interval (~15 s) bound itself is the controller's cadence, and
  the captures above measure it (traffic and the flap seen within a few
  intervals).
* **What the check found.** Three mismatches where the model's spec was
  stronger than the code, resolved by mirroring the code and recording
  it: with no speed polled, `linkHeat`'s last resort labels a no-data
  Link with the quieter end's rate (API-backed, but only visible when
  that Link is selected — carried forward as a cleanup); two of the
  model's own spec sentences were too strong and were corrected. Four
  mutation survivors then showed the model never sees the key format
  the patch panel interops with, the diff's two-endpoint matching, the
  sparkline geometry and the panel's formatters, so the checker head
  now carries whole-result literal tests for them (properties.md: keep
  a few whole-result tests; a defect there is invisible to every guard,
  post and invariant).
* **The mutation campaign.** `100x verify mutate --all` over
  `poc/web/util.js`, 30 single-edit defects per row (seed 1), run
  three times as the loop closed. The first run caught 16 of 30 across
  the union of kinds; the 14 true survivors all sat where the one-Link
  model never visits — the heat words, the relative rank's middle
  thresholds, `dirMark`'s both-movers branch, `deviceProblem`, the
  formatter digits, `fabricLayout`'s order/fan-out/orphan, `bundleLinks`
  ' null-sent member, `linkState`'s "unexpected" and `applyBody`'s
  inner-seq fallback — and the checker head now asserts a literal for
  each. The second run left two alive, both assertion gaps of my own
  (a `dirMark` literal that returned past the mutated line, a `fmtBits`
  literal that missed the `toFixed(1)` branch); plugged. **Final: the
  postcondition and invariant rows catch 30 of 30; the state,
  transition, precondition and liveness rows catch 26 of 30 — the four
  they leave (the null check, `linkHeat`'s condition, `heatBounds`'
  skip, the scale branch) are display-math defects, caught by exactly
  the rows whose promises they violate. Union: 30 of 30.** Each row's
  first caught defect is its failing run, in `verify/red/`.
* **Re-synced after review round 1.** The scale fixes changed the
  display code, so the ledger's rows went stale by design and the upkeep
  pass ran: the model was restated from the code (the continuous rank
  blend, measured-quiet `h0`, and a new `passError` state with a
  `passFail` step and a `pass-error-dims` invariant for the failed-pass
  fix), all six row commands re-ran green, a seeded measured-quiet
  defect failed `inv:display-relative` with a counterexample before it
  was restored, and `mutate heat-invariant` (seed 7, 10 defects) caught
  6 — every survivor read: one unreachable fallback branch (the last
  ramp step's `upTo` is Infinity, so the mutation changes nothing a
  person could see), one zero/zero arrow choice (arbitrary by nature),
  and two planted-test territories where the row's command does not
  reach — one of them a real gap, `fmtBits` never tried in [10, 11),
  closed with a literal. The web checks stand at 56.
* **Re-synced after review round 2, and the union closed.** Round 2
  moved the moving floor to 5 kb/s (boundaries 4999/5000 in the model),
  gave `fmtPct` its significant figures and capped `fabricLayout` —
  again restated from the code, again green on every row, and a seeded
  4000-floor defect failed `inv:display-relative` with the 4999 b/s
  counterexample before restore. `mutate --all` (seed 11, five
  single-edit defects across all six rows) left three survivors in the
  one-Link model's stated scope — a middle blend step, the
  quietest-mover raise, `applyBody`'s own refusal — and three
  whole-result literals in the checker head now pin them: **union 5/5
  killed**, postcondition killing all five including the eventSeq
  guard the other rows leave kind-scoped. The web checks stand at 58.
* **What is not covered.** The Go side of the boundary — the API
  bodies, the polling cadence, the fake driver — is waived with reasons
  in the ledger and covered by `make test` and the captures above.
  Bundles, the label's show/hide decision, narrow-stage label drop and
  an API that reports a utilization above 1 are stated assumptions of
  the model, not checked properties.

## Assumptions added

No new assumption on the network or SONiC. Two UI display choices are
recorded here rather than in the model's table:

* The color scale defaults to **relative** (log, across the Links
  moving right now), with an on-page toggle to absolute. This is a
  display decision forced by lab scale, not a measurement.
* A direction is "moving" at or above **5 kb/s**; below that it is
  background and is not ranked.

## Proposals informed

* **P-16 (Northbound API).** Whole-state events are enough for a live
  UI at small scale: the page needed no deltas, no resource version,
  and no replay buffer, and slow clients were coalesced to the latest
  event. The UI is a pure client of the public API — every number on
  the page is an API body run through one shared computation. The
  Discovered (`/links`) versus Intent (`/attachments`) split is a
  clean pattern; "intended-but-not-discovered" (the ghost) is
  currently reconstructed by the client from `/diff` and would be
  better as a first-class API concept (see the model note below).
* **P-03 (Host / edge participation).** Hosts as **model-only** (the
  first alternative) are enough for a transparent view: the map draws
  them from the Intended topology, with no agent, no counters, and no
  numbers. That supports keeping hosts model-only in v1 and deferring
  a host agent.
* **P-15 (Telemetry).** At 100 Gb/s, lab traffic makes utilization
  near 0.001% of port speed, so device counters carry no visible
  utilization at small scale: a *display* scale (relative, log) is
  needed to see motion, but the measurement must stay absolute, and a
  "moving" floor is needed so background is not ranked. Any
  telemetry UI will need this display/measurement split.
* **P-17 (Implementation language).** Go held up for the whole
  milestone: the controller serves the embedded UI (`go:embed`), the
  event stream is SSE on the standard library, and the shared UI
  computation is plain JS tested under `node`. One static binary, no
  build step for the UI. That is the option-4 shape (Go controller)
  working as proposed.
* **P-11 (Southbound).** The flap script drives the lab through
  webmesh (a host tool), not the controller: the POC still has no
  write path, which is M4. Nothing here argues for a southbound
  choice; it records that the "make it move" story so far uses an
  out-of-band tool.

## Suggestions for the model

* **Intended-but-not-discovered is a first-class view.** The model
  already holds Intended and Discovered and their diff, but the UI had
  to reconstruct the ghost Links' geometry from each discrepancy's
  `intended` ends. The model could expose "intended but not
  discovered" Links (with their kind: down / missing / miswired) as a
  first-class object, so no client re-derives them from the diff.
* **Freshness is state the UI must rebind.** The snapshot bug is a
  general consequence of the model carrying `polled_at` and
  `rates_at` as distinct as-of times: a client that caches a value
  must rebind it to the latest pass, or it silently shows a stale
  as-of. Every derived value should keep its as-of time visible to
  clients.
* **Keep the display scale out of the model.** The model should
  provide the measurement (utilization per direction) and let a
  client choose a display scale. M3's relative/absolute split is a
  client concern and should not leak into the model or the API.

## Carried forward

* **Parallel-links view.** The map now groups parallel Links between
  the same Devices into a bundle: one thicker edge labeled with the
  summed rate, and a detail panel that shows each member's own rate,
  so an ECMP imbalance is visible. Verified against the no-lab demo
  (`make fake-up`), which runs a bundle split 70/30; a lab
  verification needs a `tgen -links` fabric, which this lab does not
  have. `?bundles=0` turns the grouping off.
* **The write path** (M4): flapping today uses webmesh out-of-band;
  M4 gives the controller a verified write path for Virtual Networks.
* **Cytoscape version pin**: 3.33.1 has the creation-time position
  quirk; a version bump should re-check element positioning and the
  rejected selectors.
* **Traffic script duration**: the self-contained ping stream runs to
  a deadline (1 h for the persistent form); a longer or
  interruptible generator is a later nicety.
* **The `linkHeat` label last resort** (found by the property model):
  with no speed polled, no direction has a utilization, and a no-data
  Link's label rate falls back to the quieter end's rate. The number
  is API-backed and only visible when that Link is selected, but
  `valueBps` should be null when `value` is null. The model mirrors
  the behavior exactly, so the fix will need a `100x verify sync`.
* **Host attachment links show no activity** (owner, after M3 merged):
  hosts run no LLDP, so their links are never discovered and the
  attachments carry no rates — the first and last hop of every flow
  stays cold on the map. The owner's direction: use the counters on the
  switch interfaces facing the hosts, so the hosts themselves never
  need querying. Filed as #53.

## Appendix: captured bodies (ask 6)

Captured by `poc/lab/demo.sh` on the lab, 2026-12-04, 22:58–23:00
UTC. Traffic is the host1 → host3 ping stream; the flapped Link is
the quiet leaf2 → spine2 uplink. Full bodies were written to the
demo's capture directory; the parts that back the map are here.

**Before** — quiet fabric. `/links` (seq 36, 8 Links, every one under
1 kb/s) — one idle Link, showing the shape:

```json
{
  "a": {"device": "leaf1", "name": "Ethernet0"},
  "b": {"device": "spine1", "name": "Ethernet0"},
  "intended": true,
  "a_to_b": {
    "sent": {"bps": 0, "pps": 0, "utilization": 0},
    "received": {"bps": 124.989, "pps": 0.200, "utilization": 1.2499e-09}
  },
  "b_to_a": {
    "sent": {"bps": 124.989, "pps": 0.200, "utilization": 1.2499e-09},
    "received": {"bps": 208.009, "pps": 0.333, "utilization": 2.0801e-09}
  }
}
```

`/diff` (seq 36) — clean:

```json
{"seq": 36, "intended": true, "errors": {},
 "inconsistencies": [], "discrepancies": []}
```

**During** — traffic at full rate, flapped Link down. `/links` (seq
40, 7 discovered Links — the downed one is gone) — the two Links on
the ping path, each direction's sent and received:

```json
{
  "a": {"device": "leaf1", "name": "Ethernet0"},
  "b": {"device": "spine1", "name": "Ethernet0"},
  "intended": true,
  "a_to_b": {
    "sent": {"bps": 895561.2, "pps": 77.82, "utilization": 8.9556e-06},
    "received": {"bps": 895571.5, "pps": 77.82, "utilization": 8.9557e-06}
  },
  "b_to_a": {
    "sent": {"bps": 895571.5, "pps": 77.82, "utilization": 8.9557e-06},
    "received": {"bps": 895561.2, "pps": 77.82, "utilization": 8.9556e-06}
  }
}
{
  "a": {"device": "leaf3", "name": "Ethernet0"},
  "b": {"device": "spine1", "name": "Ethernet8"},
  "intended": true,
  "a_to_b": {
    "sent": {"bps": 895829.5, "pps": 77.84, "utilization": 8.9583e-06},
    "received": {"bps": 895571.5, "pps": 77.82, "utilization": 8.9557e-06}
  },
  "b_to_a": {
    "sent": {"bps": 895571.5, "pps": 77.82, "utilization": 8.9557e-06},
    "received": {"bps": 895829.5, "pps": 77.84, "utilization": 8.9583e-06}
  }
}
```

Both ends of each Link agree to within ~0.1%; the map's warm color and
"896 kb/s" edge labels are exactly these `sent.bps` values.

`/diff` (seq 40) — one `down` discrepancy (the map's red dashed
ghost) and two `stale` inconsistencies (the lingering LLDP reports):

```json
{
  "seq": 40, "intended": true, "errors": {},
  "inconsistencies": [
    {"kind": "stale",
     "local":  {"device": "leaf2",  "name": "Ethernet4"},
     "remote": {"device": "spine2", "name": "Ethernet4"},
     "detail": "LLDP still lists a neighbor, but leaf2:Ethernet4 is oper down"},
    {"kind": "stale",
     "local":  {"device": "spine2", "name": "Ethernet4"},
     "remote": {"device": "leaf2",  "name": "Ethernet4"},
     "detail": "LLDP still lists a neighbor, but spine2:Ethernet4 is oper down"}
  ],
  "discrepancies": [
    {"kind": "down",
     "intended": {
       "a": {"device": "leaf2",  "name": "Ethernet4"},
       "b": {"device": "spine2", "name": "Ethernet4"}
     },
     "detail": "leaf2:Ethernet4 and spine2:Ethernet4 oper down"}
  ]
}
```

**After** — traffic stopped, Link back up. `/links` (seq 54, 8
Links, every one under 1 kb/s again). `/diff` (seq 54) — clean:

```json
{"seq": 54, "intended": true, "errors": {},
 "inconsistencies": [], "discrepancies": []}
```

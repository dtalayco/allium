// verify/check.mjs — the heat map's promise, as a model the checker
// visits exhaustively.
//
// The promise (project.md, Must not break): the heat map never shows a
// number or color that the API does not back. The part of the software
// that carries it is the page's own computation — the sequence rule,
// the event normalization and the per-edge display, now in
// poc/web/util.js (eventSeq, applyBody, edgeDisplay) so this check can
// run the same code the screen does.
//
// The model: one Link between two Devices, one page, one world (the
// controller's truth). The world changes one thing at a time (traffic,
// a flap, a speed poll); a poll pass delivers the truth through the
// page's real applyBody, and the page's display is recomputed with its
// real edgeDisplay. The spec below restates the promises in its own
// words with its own numbers, so a defect in the page's computation
// cannot define its own correctness.
//
// Run: node verify/check.mjs [--json]
// Per ledger row: node verify/kind-filter.mjs <kind>
// Bounds: MAX_STATES / MAX_DEPTH / MAX_PINS / MAX_OFF_MODEL as in the
// engine below.

// ---- The implementation under test. --------------------------------
// The project's own functions, imported from the page. The guards and
// postconditions tie them to the spec; the model never reimplements
// them.

import {
  linkKey, bundleKey, bundleLinks, applyBody, edgeDisplay, linkState, sparkSeries, sparkPath,
  fmtBits, fmtPct, heatLabel, relativeClass, relativeMovingClass, dirMark, deviceProblem, fmtTime,
  fabricLayout,
} from "../poc/web/util.js";

// ---- Whole-result tests. ------------------------------------------
// The model states the page's promises; these literal tests catch what
// the model does not model: the key format the patch panel interops
// with, the diff's two-endpoint matching, the history sparkline's
// numbers, and the panel's formatters. A defect here is invisible to
// every guard, post and invariant, and these are the checks that see
// it (properties: keep a few whole-result tests). They run before the
// engine, so a failure exits before any state is visited.
try {
  const eq = (got, want, what) => {
    const a = JSON.stringify(got), b = JSON.stringify(want);
    if (a !== b) throw new Error(`${what}: got ${a}, want ${b}`);
  };
  // The Link key: device:port pairs, the lower end first, joined "<->".
  // Both orders of the ends, because the join is a conditional and a
  // defect in either branch must be seen.
  eq(linkKey({ a: { device: "leaf1", name: "Ethernet0" }, b: { device: "spine1", name: "Ethernet0" } }),
    "leaf1:Ethernet0<->spine1:Ethernet0", "linkKey");
  eq(linkKey({ a: { device: "spine1", name: "Ethernet0" }, b: { device: "leaf1", name: "Ethernet0" } }),
    "leaf1:Ethernet0<->spine1:Ethernet0", "linkKey with the ends reversed");
  eq(bundleKey("spine1", "leaf1"), "leaf1<->spine1", "bundleKey with the ends reversed");
  // A discrepancy that names only one end of the Link does not name it.
  eq(linkState(
    { a: { device: "leaf1", name: "Ethernet0" }, b: { device: "spine1", name: "Ethernet0" }, a_to_b: null, b_to_a: null },
    { discrepancies: [{ kind: "down", intended: { a: { device: "leaf9", name: "Ethernet9" }, b: { device: "spine1", name: "Ethernet0" } } }] },
  ), "ok", "linkState with a one-end match");
  // The history series drops the samples without a rate, never zeroes them.
  eq(sparkSeries([{ rates: { out_bps: 5 } }, { rates: {} }, null, { rates: { out_bps: 7 } }]), [5, 7], "sparkSeries");
  // The sparkline: fewer than two values is empty; two values are a line.
  eq(sparkPath([1]), "", "sparkPath with one value");
  eq(sparkPath([1, 2], 236, 34), "0.0,17.0 236.0,3.0", "sparkPath with two values");
  // The panel's formatters: the known rate/speed pair, to the digit.
  eq(fmtBits(958400), "958 kb/s", "fmtBits");
  eq(fmtBits(null), "—", "fmtBits with no data");
  eq(fmtPct(0.1234), "12.3%", "fmtPct");
  // A discovered Link a diff calls miswired is wrong and not a ghost.
  const wrongEnd = { device: "leaf1", name: "Ethernet8" };
  const rightEnd = { device: "spine1", name: "Ethernet0" };
  const mis = edgeDisplay("absolute",
    [{ a: wrongEnd, b: rightEnd, a_to_b: null, b_to_a: null }],
    { discrepancies: [{ kind: "miswired", intended: { a: { device: "leaf1", name: "Ethernet0" }, b: rightEnd }, discovered: { a: wrongEnd, b: rightEnd } }] },
    linkKey({ a: wrongEnd, b: rightEnd }));
  eq([mis.ghost, mis.wrong], [false, true], "edgeDisplay of a miswired Link");
  // The heat words: the legend and the panel speak them, and the
  // model states classes, not words.
  eq(heatLabel("h0"), "quiet", "heatLabel h0");
  eq(heatLabel("h1"), "low", "heatLabel h1");
  eq(heatLabel("h2"), "medium", "heatLabel h2");
  eq(heatLabel("h3"), "high", "heatLabel h3");
  eq(heatLabel("h4"), "hot", "heatLabel h4");
  eq(heatLabel("hX"), "no data", "heatLabel unknown");
  eq(heatLabel(null), "no data", "heatLabel null");
  // The relative rank's middle: one Link only ever ranks at t = 0.6
  // (the mid pin) or t = 1 (the busiest of two movers), so these
  // literals pin the thresholds the model cannot visit.
  eq(relativeClass(1e-5, 1e-6, 1e-4), "h2", "relativeClass mid of a 100x range");
  eq(relativeClass(3e-6, 1e-6, 1e-4), "h1", "relativeClass low mover");
  eq(relativeClass(1e-4, 1e-6, 1e-4), "h4", "relativeClass busiest");
  eq(relativeClass(1, 0, 5), null, "relativeClass refuses min <= 0");
  // The middle steps and the raise belong to sets of several Links,
  // which the one-Link model never visits; these literals pin them so
  // a mutation campaign's edits there are caught here too (seed 11
  // survivors :91 and :160). t = 0.7 of a 10x range is the high step;
  // the quietest mover of a 100x range is raised off the not-moving
  // color to h1.
  eq(relativeClass(5.0119e-5, 1e-5, 1e-4), "h3", "relativeClass high mover of a 10x range");
  eq(relativeMovingClass(1e-6, 1e-6, 1e-4), "h1", "relativeMovingClass raises the quietest mover off h0");
  // applyBody's own refusal: the model pre-filters seq, so the page's
  // real rejection path is pinned here (seed 11 survivor :217).
  eq(applyBody(3, { seq: 2, links: [] }, null).applied, false, "applyBody refuses an older event itself");
  eq(relativeClass(-1, 1, 5), null, "relativeClass refuses value <= 0");
  eq(relativeClass(1, 5, 2), null, "relativeClass refuses max < min");
  // The direction word on the label: both ways, the both-movers case
  // that returns past the 2x rule, and the idle null.
  eq(dirMark(12000, 6000), "both", "dirMark symmetric movers");
  eq(dirMark(20000, 6000), "ab", "dirMark both movers past 2x, ab hotter");
  eq(dirMark(6000, 20000), "ba", "dirMark both movers past 2x, ba hotter");
  eq(dirMark(12000, 500), "ab", "dirMark one mover");
  eq(dirMark(0, 0), null, "dirMark idle");
  // applyBody's topology fallback: the seq can ride on the inner body.
  const tb = applyBody(-1, { links: { links: [], seq: 3 } }, null);
  eq([tb.applied, tb.seq], [true, 3], "applyBody topology seq fallback");
  // The diff's state words beyond wrong/one-sided.
  eq(linkState(
    { a: { device: "leaf1", name: "Ethernet0" }, b: { device: "spine1", name: "Ethernet0" }, a_to_b: null, b_to_a: null },
    { discrepancies: [{ kind: "unexpected", discovered: { a: { device: "leaf1", name: "Ethernet0" }, b: { device: "spine1", name: "Ethernet0" } } }] },
  ), "unexpected", "linkState unexpected");
  // Device nodes: the unreachable state and its reason.
  eq(deviceProblem({ reachable: false, error: "no route" }), { state: "unreachable", detail: "no route" }, "deviceProblem unreachable");
  eq(deviceProblem({ reachable: true }), { state: "ok", detail: "" }, "deviceProblem ok");
  // The panel's formatters, to the digit: every branch of the
  // multiplier ladder, including the ten-to-hundred one.
  eq(fmtBits(958), "958 b/s", "fmtBits below the kilobit");
  eq(fmtBits(9584), "9.58 kb/s", "fmtBits small multiplier");
  eq(fmtBits(95840), "95.8 kb/s", "fmtBits ten-to-hundred multiplier");
  eq(fmtBits(958400), "958 kb/s", "fmtBits hundred-plus multiplier");
  eq(fmtBits(9584000), "9.58 Mb/s", "fmtBits Mb");
  eq(fmtBits(2.5e9), "2.50 Gb/s", "fmtBits Gb");
  // The clock: milliseconds are exactly three digits, and bad input
  // never throws and never shows a number.
  const clock = fmtTime("2026-12-06T10:00:03.214Z");
  if (!/^\d{2}:\d{2}:\d{2}\.\d{3}$/.test(clock)) throw new Error(`fmtTime milliseconds: got ${clock}`);
  eq(fmtTime(null), "—", "fmtTime null");
  eq(fmtTime("garbage"), "—", "fmtTime garbage");
  // The layout: numeric order, hosts under their leaf, nobody outside
  // the stage — an orphan host included.
  const lp = fabricLayout(["spine2", "spine10"], [], 1000, 600);
  if (!(lp.spine2.x < lp.spine10.x)) throw new Error(`fabricLayout numeric order: ${lp.spine2.x} !< ${lp.spine10.x}`);
  const hp = fabricLayout(
    ["leaf1", "host1", "host2"],
    [{ device: "host1", via: { device: "leaf1", name: "Ethernet0" } }, { device: "host2", via: { device: "leaf1", name: "Ethernet4" } }],
    1000, 600);
  eq(hp.host1.y, 600 * 0.84, "fabricLayout host row");
  if (!(hp.host1.x < hp.host2.x)) throw new Error("fabricLayout hosts fan out");
  const op = fabricLayout(["hostA"], [{ device: "hostA", via: { device: "leafX", name: "Ethernet0" } }], 1000, 600);
  if (!(op.hostA.x >= 0 && op.hostA.x <= 1000)) throw new Error(`fabricLayout orphan host x: ${op.hostA.x}`);
  // The bundle's direction: a member without sent data leaves the
  // direction null, and never crashes on it.
  const bl = bundleLinks([
    { a: { device: "leaf1" }, b: { device: "spine1" }, a_to_b: { sent: { bps: 100, pps: 1, utilization: 0.001 } }, b_to_a: { sent: { bps: 200, pps: 2, utilization: 0.002 } } },
    { a: { device: "spine1" }, b: { device: "leaf1" }, a_to_b: null, b_to_a: null },
  ]);
  eq(bl.length, 1, "bundleLinks one bundle");
  eq([bl[0].a_to_b, bl[0].b_to_a], [null, null], "bundleLinks null-sent member");
} catch (e) {
  console.error("check.mjs: a whole-result test failed: " + (e instanceof Error ? e.message : String(e)));
  process.exit(1);
}

// The one Link under test, and its key.
const A = { device: "leaf1", name: "Ethernet0" };
const B = { device: "spine1", name: "Ethernet0" };
const KEY = linkKey({ a: A, b: B });

// The world's rate values: null (no counters yet), idle and both sides
// of the moving floor (4999 / 5000 b/s), and the utilization boundaries
// of the absolute ramp on a 1e11 bps port (0.05, 0.25, 0.6, 0.9, 1.0).
const HI = [null, 0, 4999, 5000, 5e9, 2.5e10, 6e10, 9e10, 1e11];
const LO = [null, 0, 4999, 5000];
const SPEED = 1e11;

// The API-shaped body of the Link, with the utilization the
// controller's own arithmetic gives (rate / speed). The model builds
// the body; the page's functions read it. Directions are canonical:
// the hotter rate rides a_to_b.
const mkLink = (t) => ({
  a: A,
  b: B,
  a_to_b: t.hi == null ? null : { sent: { bps: t.hi, utilization: t.speed == null ? null : t.hi / t.speed } },
  b_to_a: t.lo == null ? null : { sent: { bps: t.lo, utilization: t.speed == null ? null : t.lo / t.speed } },
});

// The diff, in the page's body shape and in the model's shape.
const diffBody = (d) => (d == null ? null : { discrepancies: d.down ? [{ kind: "down", intended: { a: A, b: B } }] : [] });
const fromDiff = (body) => (body == null ? null : { down: (body.discrepancies || []).some((x) => x.kind === "down") });

// ---- The spec. Written in the model's own words, with its own
// numbers, independent of the code under test.

const FLOOR = 5000; // the moving floor, b/s (5 kb/s; util.js MOVING_FLOOR_BPS)
const rampSpec = (u) => (u == null ? null : u < 0.05 ? "h0" : u < 0.25 ? "h1" : u < 0.6 ? "h2" : u < 0.9 ? "h3" : "h4");
// The guard, in words: an event is applied when its seq is newer than
// the page's, equal to it (within a pass the rates event is newer
// data), or when either side has no seq yet.
const seqSpec = (pageSeq, bodySeq) => bodySeq == null || pageSeq < 0 || bodySeq >= pageSeq;
// The page's seq, capped so the unbounded pass counter stays finite.
const canonSeq = (pageSeq, bodySeq) => (bodySeq == null ? pageSeq : pageSeq < 0 ? 0 : Math.min(bodySeq, 1));
// A ghost: the diff names the Link and it is not discovered.
const ghostSpec = (diff, shown) => diff != null && diff.down === true && shown == null;
// What the page shows for a pass of the world: the discovered rates,
// or nothing for a Link that is down.
const shownSpec = (t) => (t.down ? null : { hi: t.hi, lo: t.lo, speed: t.speed });
const heatSpec = (shown) => (shown == null || shown.speed == null || shown.hi == null ? null : shown.hi / shown.speed);
// The relative rank, restated from the promises: the moving set is
// every direction at or above the floor with a utilization; the rank
// blends continuously toward the top of the range as the span closes
// (an even or lone set reads busiest), a set with spread ranks by the
// log ratio, and the quietest step is raised so moving never reads
// not-moving. One Link's heat is its hottest mover, so for one unit
// the class is the top of the range, the not-moving color for a
// measured Link, or no data.
const relClsSpec = (shown) => {
  if (shown == null) return null;
  const uHi = shown.hi == null || shown.speed == null ? null : shown.hi / shown.speed;
  const uLo = shown.lo == null || shown.speed == null ? null : shown.lo / shown.speed;
  const hiMoves = shown.hi != null && shown.hi >= FLOOR && uHi != null && uHi > 0;
  const loMoves = shown.lo != null && shown.lo >= FLOOR && uLo != null && uLo > 0;
  if (hiMoves || loMoves) return "h4";
  return uHi != null ? "h0" : null;
};
const clsSpec = (scale, shown) => (scale === "absolute" ? rampSpec(heatSpec(shown)) : relClsSpec(shown));
// The label shows the bit rate of the direction that set the heat.
// When no direction has a utilization (the speed is unpolled), the
// code's last resort is the quieter end's rate — mirrored here exactly,
// because the model is a claim about the software as it is. That
// number is still API-backed, so the promise holds; the quirk is
// noted in the milestone note.
const labelSpec = (shown) => {
  if (shown == null) return null;
  const uHi = shown.hi == null || shown.speed == null ? null : shown.hi / shown.speed;
  if (uHi != null) return shown.hi; // the hotter direction sets the value, equal rates included
  return shown.lo; // no utilization at all: the code takes the far end's rate
};
// The page shows the current truth: the rates, the discovery and the
// diff all agree with the world.
const shownIsCurrent = (s) =>
  (s.shown == null) === s.wDown &&
  (s.shown == null || (s.shown.hi === s.wHi && s.shown.lo === s.wLo && s.shown.speed === s.wSpeed)) &&
  (s.diff == null || s.diff.down === s.wDown);

// ---- The model. ----

const model = {
  name: "the heat map's page: one Link, one pass guard, two scales, a stream, and a failed pass",
  assumptions: [
    "one Link between two Devices, its two directions canonicalized to the hotter rate (hi) and the quieter (lo); which end counted what is left out, because every stated property reads the hotter direction's rate",
    "the port speed is 1e11 bps or unpolled (null), and the counters never exceed the port, so a utilization stays in 0..1; an API reporting more is outside the model",
    "the pass counter is unbounded; the model caps the page's seq at {-1, 0, 0.5, 1} so older, equal, newer and fractional passes all stay reachable in a finite state",
    "the world changes one thing at a time, and a new traffic level, a flap or a speed poll is possible only after the page has shown the current truth: the operator's pace. The controller's own cadence (about one pass every 5 s) is outside the model",
    "a down Link is not discovered: the world carries no counters for it, and after recovery its counters settle to idle. A Link discovered while a stale diff still names it draws red with its heat class underneath; the model tracks the ghost and the heat class, and the red rule rests on the diff's own field",
    "the three-interval (~15 s) bound of the liveness property is about the controller delivering each pass on time and the stream carrying it; the lab captures in the milestone note measure it. This model checks the page's half: an applied pass is shown in the same step, an older pass is never shown, and the stream recovers",
    "the label's show/hide decision (dropped on a narrow stage, shown on the top movers or a selection) is layout: the model checks the rate the label would show, not whether it shows",
    "a failed pass dims the page but does not change the world: the fabric's truth is independent of the controller's read, and the banner's text belongs to the screen, not the model",
    "the rank blend's middle steps belong to sets of several Links; one Link ranks its own hottest mover at the top of the live range, and the planted web tests pin the blend's continuity across the old pin threshold",
    "bundles are left out: one Link means the grouping is the identity, and bundleLinks keeps its planted tests",
    "strong fairness: every step that stays possible is eventually taken",
  ],
  // Every refusal in the model hands the state back as it was, so a
  // step that quietly changes the world anyway is a fault.
  refuses: "unchanged",
  init: () => ({
    wHi: null, wLo: null, wSpeed: null, wDown: false,
    shown: null, diff: null, seq: -1,
    scale: "relative", stream: "waiting",
    ghost: false, cls: null, labelBps: null,
    passError: false,
  }),
  terminal: () => false,
  actions: [
    {
      name: "poll",
      // Both event shapes the controller sends, and the seq values
      // that matter: older, equal, newer, two newer, fractional, and
      // none. A guard is only checked against a value somebody tried.
      params: (s) => {
        const seqs = [null, s.seq - 1, s.seq, s.seq + 1, s.seq + 2, s.seq + 0.5];
        return seqs.flatMap((seq) => ["rates", "topology"].map((shape) => ({ seq, shape })));
      },
      pre: (s, p) => s.stream !== "lost" && seqSpec(s.seq, p.seq),
      apply: (s, p) => {
        if (s.stream === "lost" || !seqSpec(s.seq, p.seq)) return { ...s };
        const units = s.wDown ? [] : [mkLink({ hi: s.wHi, lo: s.wLo, speed: s.wSpeed })];
        const prev = diffBody(s.diff);
        const r = p.shape === "rates"
          ? applyBody(s.seq, { seq: p.seq, links: units }, prev)
          : applyBody(s.seq, { links: { links: units, seq: p.seq }, diff: diffBody({ down: s.wDown }) }, prev);
        if (!r.applied) return { ...s };
        const shown = shownSpec({ hi: s.wHi, lo: s.wLo, speed: s.wSpeed, down: s.wDown });
        const d = edgeDisplay(s.scale, r.body.links, r.body.diff, KEY);
        return {
          ...s,
          shown,
          diff: fromDiff(r.body.diff),
          seq: canonSeq(s.seq, p.seq),
          ghost: d.ghost,
          cls: d.cls,
          labelBps: d.labelBps,
          passError: false,
        };
      },
      // One clause for each field the step changes.
      post: [
        (before, after) => {
          const want = shownSpec({ hi: before.wHi, lo: before.wLo, speed: before.wSpeed, down: before.wDown });
          return ((after.shown === null && want === null) ||
            (after.shown !== null && want !== null && after.shown.hi === want.hi && after.shown.lo === want.lo && after.shown.speed === want.speed)) ||
            "a poll shows the pass body it was given: the discovered rates, or nothing for a down Link";
        },
        (before, after, p) =>
          (p.shape === "topology"
            ? after.diff !== null && after.diff.down === before.wDown
            : (after.diff === null && before.diff === null) || (after.diff !== null && before.diff !== null && after.diff.down === before.diff.down)) ||
          "a topology event carries the diff; a rates event keeps the one the page has",
        (before, after, p) => after.seq === canonSeq(before.seq, p.seq) || "the shown seq becomes the pass seq, capped",
        (before, after) =>
          (after.ghost === ghostSpec(after.diff, after.shown) &&
            after.cls === clsSpec(after.scale, after.shown) &&
            after.labelBps === labelSpec(after.shown)) ||
          "what the map shows equals the computation over the event's data",
        (before, after) => after.passError === false || "a good pass ends the dimming: the map claims the pass it shows",
        (before, after) => (after.scale === before.scale && after.stream === before.stream) || "a poll changes neither the scale nor the stream",
      ],
    },
    {
      name: "traffic",
      // The world starts, stops or shifts traffic: zero, both sides
      // of the moving floor, and the ramp boundaries.
      params: () => {
        const ok = (hi, lo) => (hi == null ? lo == null : lo == null || lo <= hi);
        const out = [];
        for (const hi of HI) for (const lo of LO) if (ok(hi, lo)) out.push({ hi, lo });
        return out;
      },
      pre: (s, p) =>
        shownIsCurrent(s) && !s.wDown &&
        (p.hi == null ? p.lo == null : p.lo == null || p.lo <= p.hi) &&
        (s.wSpeed == null ||
          ((p.hi == null || p.hi <= s.wSpeed) && (p.lo == null || p.lo <= s.wSpeed))),
      apply: (s, p) => {
        const ok = (hi, lo) => (hi == null ? lo == null : lo == null || lo <= hi);
        const allowed =
          shownIsCurrent(s) && !s.wDown && ok(p.hi, p.lo) &&
          (s.wSpeed == null || ((p.hi == null || p.hi <= s.wSpeed) && (p.lo == null || p.lo <= s.wSpeed)));
        return allowed ? { ...s, wHi: p.hi, wLo: p.lo } : { ...s };
      },
      post: [
        (before, after, p) => (after.wHi === p.hi && after.wLo === p.lo) || "the world carries exactly the rates the step was given",
        (before, after) =>
          (after.shown === before.shown && after.diff === before.diff && after.seq === before.seq &&
            after.scale === before.scale && after.stream === before.stream &&
            after.ghost === before.ghost && after.cls === before.cls && after.labelBps === before.labelBps) ||
          "traffic moves the world, never the page: the display keeps the last pass until a poll lands",
      ],
    },
    {
      name: "flap",
      pre: (s) => shownIsCurrent(s) && !s.wDown,
      apply: (s) => (shownIsCurrent(s) && !s.wDown ? { ...s, wHi: null, wLo: null, wDown: true } : { ...s }),
      post: [
        (before, after) => (after.wHi === null && after.wLo === null && after.wDown === true) || "a flap takes the Link out of discovery: no counters, named down",
        (before, after) => (after.shown === before.shown && after.diff === before.diff && after.seq === before.seq) || "a flap moves the world, never the page",
      ],
    },
    {
      name: "unflap",
      pre: (s) => shownIsCurrent(s) && s.wDown,
      apply: (s) => (shownIsCurrent(s) && s.wDown ? { ...s, wHi: 0, wLo: 0, wDown: false } : { ...s }),
      post: [
        (before, after) => (after.wHi === 0 && after.wLo === 0 && after.wDown === false) || "recovery brings the Link back with idle counters",
        (before, after) => (after.shown === before.shown && after.diff === before.diff && after.seq === before.seq) || "recovery moves the world, never the page",
      ],
    },
    {
      name: "speedPoll",
      pre: (s) => shownIsCurrent(s) && s.wSpeed == null,
      apply: (s) => (shownIsCurrent(s) && s.wSpeed == null ? { ...s, wSpeed: SPEED } : { ...s }),
      post: [
        (before, after) => after.wSpeed === SPEED || "the speed poll fills the port speed",
        (before, after) => (after.shown === before.shown && after.diff === before.diff && after.seq === before.seq) || "the speed poll moves the world, never the page",
      ],
    },
    {
      name: "toggle",
      pre: () => true,
      apply: (s) => {
        const scale = s.scale === "relative" ? "absolute" : "relative";
        const units = s.shown == null ? [] : [mkLink(s.shown)];
        const d = edgeDisplay(scale, units, diffBody(s.diff), KEY);
        // A failed pass keeps its dim: the toggle redraws at the new
        // scale, and the map still claims no data.
        return { ...s, scale, ghost: d.ghost, cls: s.passError ? null : d.cls, labelBps: s.passError ? null : d.labelBps };
      },
      post: [
        (before, after) => after.scale === (before.scale === "relative" ? "absolute" : "relative") || "the toggle flips the scale",
        (before, after) =>
          (after.ghost === ghostSpec(after.diff, after.shown) &&
            after.cls === (after.passError ? null : clsSpec(after.scale, after.shown)) &&
            after.labelBps === (after.passError ? null : labelSpec(after.shown))) ||
          "the redraw equals the computation at the new scale",
        (before, after) => (after.shown === before.shown && after.diff === before.diff && after.seq === before.seq && after.passError === before.passError) || "the toggle changes no data",
      ],
    },
    {
      name: "passFail",
      // The controller's pass failed: the topology event carries only
      // an error, and no rates event follows while the failure stands.
      // The page keeps the last data but stops claiming it is current:
      // the banner says what failed and the edges dim to no data.
      pre: () => true,
      apply: (s) => ({ ...s, passError: true, cls: null, labelBps: null }),
      post: [
        (before, after) => after.passError === true || "a failed pass sets the dimmed state",
        (before, after) => (after.cls === null && after.labelBps === null) || "a failed pass dims the map to no data",
        (before, after) =>
          (after.shown === before.shown && after.diff === before.diff && after.seq === before.seq &&
            after.scale === before.scale && after.stream === before.stream && after.ghost === before.ghost) ||
          "a failed pass changes no data, only what the map claims of it",
      ],
    },
    {
      name: "streamOpen",
      pre: (s) => s.stream === "waiting",
      apply: (s) => (s.stream === "waiting" ? { ...s, stream: "live" } : { ...s }),
      post: [
        (before, after) => after.stream === "live" || "the stream opens",
        (before, after) => (after.shown === before.shown && after.seq === before.seq && after.cls === before.cls) || "opening the stream changes no data",
      ],
    },
    {
      name: "streamLost",
      pre: (s) => s.stream === "live",
      apply: (s) => (s.stream === "live" ? { ...s, stream: "lost" } : { ...s }),
      post: [
        (before, after) => after.stream === "lost" || "the stream drops",
        (before, after) =>
          (after.shown === before.shown && after.diff === before.diff && after.seq === before.seq &&
            after.ghost === before.ghost && after.cls === before.cls && after.labelBps === before.labelBps) ||
          "a lost stream leaves the last data on the map, unchanged",
      ],
    },
    {
      name: "streamLive",
      pre: (s) => s.stream === "lost",
      apply: (s) => (s.stream === "lost" ? { ...s, stream: "live" } : { ...s }),
      post: [
        (before, after) => after.stream === "live" || "the stream reconnects",
        (before, after) => (after.shown === before.shown && after.diff === before.diff && after.seq === before.seq) || "reconnecting changes no data; the catch-up is a poll",
      ],
    },
  ],
  invariants: [
    { name: "state:finite", holds: (s) =>
      (s.shown == null || [s.shown.hi, s.shown.lo].every((v) => v == null || (typeof v === "number" && Number.isFinite(v)))) &&
      (s.labelBps == null || Number.isFinite(s.labelBps)) || "every rate and every label is a finite number or no data" },
    { name: "state:class-domain", holds: (s) =>
      s.cls == null || ["h0", "h1", "h2", "h3", "h4"].includes(s.cls) || "the color class is a ramp step or no data" },
    { name: "state:speed-domain", holds: (s) =>
      s.shown == null || s.shown.speed == null || s.shown.speed > 0 || "the port speed is a positive number or unpolled" },
    { name: "util-in-bounds", holds: (s) =>
      s.shown == null || [s.shown.hi, s.shown.lo].every((d) => d == null || s.shown.speed == null || (d >= 0 && d / s.shown.speed <= 1)) ||
      "utilization stays within 0..1" },
    { name: "display-absolute", holds: (s) =>
      s.scale !== "absolute" || s.passError ||
      (s.cls === rampSpec(heatSpec(s.shown)) && s.labelBps === labelSpec(s.shown)) ||
      "the absolute scale shows the ramp over the hotter direction's utilization" },
    { name: "display-relative", holds: (s) =>
      s.scale !== "relative" || s.passError ||
      (s.cls === relClsSpec(s.shown) && s.labelBps === labelSpec(s.shown)) ||
      "the relative scale ranks the moving set and shows the hotter direction's rate" },
    { name: "pass-error-dims", holds: (s) =>
      !s.passError || (s.cls === null && s.labelBps === null) ||
      "a failed pass dims the map to no data: the last pass is not current" },
    { name: "ghost-honest", holds: (s) =>
      s.ghost === ghostSpec(s.diff, s.shown) && (!s.ghost || (s.cls === null && s.labelBps === null)) ||
      "a ghost is exactly a diff-named Link that is not discovered, and it carries no numbers" },
    { name: "state:seq-domain", holds: (s) =>
      [-1, 0, 0.5, 1].includes(s.seq) || "the pass counter is the capped domain {-1, 0, 0.5, 1}" },
    // The ordering promise — the page never shows a sequence older
    // than one it has shown — is carried by guard:poll (the real
    // eventSeq against the spec) and the seq clause of post:poll, not
    // by a state invariant: one state cannot see the pass it replaced.
  ],
  liveness: [
    {
      name: "traffic-shows",
      from: (s) => s.wHi != null && s.wHi >= FLOOR && !s.wDown && !(s.shown != null && s.shown.hi != null && s.shown.hi >= FLOOR),
      to: (s) => s.shown != null && s.shown.hi != null && s.shown.hi >= FLOOR,
    },
    {
      name: "flap-shows",
      from: (s) => s.wDown && !ghostSpec(s.diff, s.shown),
      to: (s) => ghostSpec(s.diff, s.shown),
    },
    {
      name: "stream-recovers",
      from: (s) => s.stream === "lost",
      to: (s) => s.stream === "live",
    },
  ],
};

const num = (value, fallback) => (value === undefined ? fallback : Number(value));
const MAX_STATES = num(process.env.MAX_STATES, 200000);
const MAX_DEPTH = num(process.env.MAX_DEPTH, Infinity);

// ---- ENGINE. No need to edit below this line. ----
// The version of this engine. A project that copied an older one keeps working, and meets the newer checks when it copies this one again.
// To upgrade, replace everything below the ENGINE line and keep the implementation and the model. Nothing here needs a line above it
// except MAX_STATES and MAX_DEPTH, which every engine has read from there.
const ENGINE_VERSION = 2;
// A limit is a whole number, or the run is refused with the name of the limit and what was given. A typo must not switch a bound off, and a
// 0 must not quietly become another number. Infinity is the one way to say that there is no limit.
const settingProblems = [];
const setting = (name, fallback, least, whole = true) => {
  const text = process.env[name];
  if (text === undefined) return fallback;
  const value = Number(text);
  if (text.trim() !== '' && (whole ? Number.isInteger(value) : Number.isFinite(value)) && value >= least) return value;
  settingProblems.push(`${name} is ${whole ? 'a whole number' : 'a number'} from ${least}, and it is ${JSON.stringify(text)}`);
  return fallback;
};
for (const [name, value, least] of [['MAX_STATES', MAX_STATES, 1], ['MAX_DEPTH', MAX_DEPTH, 0]]) {
  if (process.env[name] !== undefined && value !== Infinity && !(Number.isInteger(value) && value >= least)) settingProblems.push(`${name} is a whole number from ${least}, and it is ${JSON.stringify(process.env[name])}`);
}
const MAX_PINS = setting('MAX_PINS', 2000, 1); // how many transitions of one step the pinned check asks about
const MAX_OFF_MODEL = setting('MAX_OFF_MODEL', 2000, 1); // how many states are followed after the code accepts a step the model forbids
const PROGRESS_SECONDS = setting('PROGRESS_SECONDS', 15, 0, false); // 0 is off
if (settingProblems.length) {
  console.error(`The settings cannot be read.\n${settingProblems.map((problem) => `  ${problem}`).join('\n')}`);
  process.exit(2);
}
const startedAt = Date.now();
let lastSaid = startedAt;
// A long run says that it is alive, on stderr so the answer on stdout stays clean. The explorer is one synchronous loop, so it asks the clock itself.
function progress(what) {
  if (!PROGRESS_SECONDS) return;
  const now = Date.now();
  if (now - lastSaid < PROGRESS_SECONDS * 1000) return;
  lastSaid = now;
  process.stderr.write(`still going after ${Math.round((now - startedAt) / 1000)} s: ${what()}\n`);
}
// A model that cannot be run is refused with a sentence and exit 2, before anything is said about it.
const cannotRead = (what) => { console.error(`The model cannot be read.\n  ${what}`); process.exit(2); };
const why = (error) => (error instanceof Error ? error.message : String(error));
const canon = (value) => {
  try {
    return JSON.stringify(value, (key, item) => (item && typeof item === 'object' && !Array.isArray(item)
      ? Object.fromEntries(Object.keys(item).sort().map((name) => [name, item[name]]))
      : item));
  } catch (error) {
    return cannotRead(`a state or a value is not plain JSON data, and states are compared as text: ${why(error)}`);
  }
};
const say = (value) => { const text = JSON.stringify(value) ?? String(value); return text.length > 150 ? `${text.slice(0, 147)}...` : text; };
const labelOf = (action, param) => (param === undefined ? action.name : `${action.name}(${JSON.stringify(param)})`);
const english = (list) => (list.length < 2 ? list.join('') : `${list.slice(0, -1).join(', ')} and ${list.at(-1)}`);
const verdict = (value) => (value === true || value === undefined ? null : typeof value === 'string' ? value : 'it is false');
// The model's own functions can throw. In a check of a state the run reached, a throw is that check failing, as a sentence with the step that led there.
// In the definition of the model (init, params, pre, terminal, a liveness test) it is a model that cannot be read, and nothing is said about it.
const thrown = (error) => `it threw: ${why(error)}`;
// A postcondition is one function or a list of clauses. The first clause that does not hold is the answer, as its sentence.
const firstBad = (post, ...args) => {
  for (const clause of [post ?? []].flat()) {
    let bad;
    try { bad = verdict(clause(...args)); } catch (error) { bad = thrown(error); }
    if (bad) return bad;
  }
  return null;
};
const invariantBad = (invariant, state) => { try { return verdict(invariant.holds(state)); } catch (error) { return thrown(error); } };
const reasoned = (value) => typeof value === 'string' && value.trim().length >= 12;

// A model that cannot be read is refused before anything is explored. An opt-out is a sentence with a reason, never a bare false.
const REFUSALS = ['either', 'throw', 'unchanged'];
const refusalOf = (action) => { const style = action.refuses ?? model.refuses ?? 'either'; return style === true ? 'either' : style; };
const problems = [];
if (model.refuses !== undefined && !REFUSALS.includes(model.refuses)) problems.push(`refuses on the model is 'throw', 'unchanged' or 'either', and it is ${say(model.refuses)}`);
if (model.pinned !== undefined && !reasoned(model.pinned)) problems.push('pinned on the model takes a sentence that says why the changed fields are not asked about. Leave it out to keep the check on');
for (const action of model.actions) {
  const at = `the step ${action.name}: `;
  if (![undefined, true, false, ...REFUSALS].includes(action.refuses)) problems.push(`${at}refuses is 'throw', 'unchanged', 'either' or false, and it is ${say(action.refuses)}`);
  if (action.leavesOut !== undefined && !reasoned(action.leavesOut)) problems.push(`${at}leavesOut takes a sentence that says why the values are left out. Leave it out to keep the check on`);
  if (action.pinned !== undefined && !reasoned(action.pinned)) problems.push(`${at}pinned takes a sentence that says why the changed fields are not asked about. Leave it out to keep the check on`);
  if (action.free !== undefined && (!action.free || typeof action.free !== 'object' || Array.isArray(action.free) || !Object.values(action.free).every(reasoned))) problems.push(`${at}free is { field: 'why' }, a sentence for each field`);
}
if (problems.length) {
  console.error(`The model cannot be read.\n${problems.map((problem) => `  ${problem}`).join('\n')}`);
  process.exit(2);
}

const keys = [];
const states = [];
const depths = [];
const out = [];
const parent = [];
const off = []; // true for a state that exists only because the code accepted a step the model forbids, or that came from one
const seen = new Map();
let truncated = false;
const stoppedBy = new Set(); // which limit ended the search: states, depth or off-model
let offCount = 0;
let transitions = 0;

const results = new Map(); // check name -> { ok, detail, trace, count }
const register = (name) => { if (!results.has(name)) results.set(name, { ok: true, more: 0, count: 0 }); return results.get(name); };
// The steps to a failure are built only for the first one, because a long run of failures must not cost a path each.
function fail(name, message, at, extra) {
  const entry = register(name);
  if (!entry.ok) { entry.more += 1; return; }
  entry.ok = false;
  entry.message = message;
  entry.labels = at === null ? [] : [...pathTo(at), ...(extra ? [extra] : [])];
  entry.at = at;
}
const pathTo = (index) => { const labels = []; for (let at = index; parent[at]; at = parent[at][0]) labels.unshift(parent[at][1]); return labels; };

function discover(state, from, label) {
  const key = canon(state);
  const known = seen.get(key);
  if (known !== undefined) return known;
  // A guard that is missing can let the code open an endless set of states, such as a payment that may be negative. The ones that come from a
  // step the model forbids are followed so the invariants judge them, up to MAX_OFF_MODEL, and the search says it was cut there.
  const outside = (typeof label === 'string' && label.startsWith('!')) || (from !== null && off[from]);
  if (outside && offCount >= MAX_OFF_MODEL) { truncated = true; stoppedBy.add('off-model'); return -1; }
  if (states.length >= MAX_STATES) { truncated = true; stoppedBy.add('states'); return -1; }
  const index = states.length;
  seen.set(key, index);
  keys.push(key);
  states.push(state);
  depths.push(from === null ? 0 : depths[from] + 1);
  out.push([]);
  off.push(outside);
  if (outside) offCount += 1;
  parent.push(from === null ? null : [from, label]);
  return index;
}

let initial;
try { initial = model.init(); } catch (error) { cannotRead(`init threw: ${why(error)}`); }
const startStates = Array.isArray(initial) ? initial : [initial];
for (const state of startStates) discover(state, null, null);
// The pinned check asks about fields, so it needs states that have them.
const fielded = startStates.every((state) => Boolean(state) && typeof state === 'object' && !Array.isArray(state));
// A step that hands back nothing, or a thing that is not a state, has not made a state. It is reported, and no state is followed from it.
const isState = (value) => value !== undefined && (!fielded || (value !== null && typeof value === 'object' && !Array.isArray(value)));
for (const invariant of model.invariants ?? []) register('inv:' + invariant.name);
for (const action of model.actions) {
  register('guard:' + action.name);
  register('post:' + action.name);
  if (fielded) register('pinned:' + action.name);
  if (action.params) register('values:' + action.name);
}
register('pure');
register('deadlock');
register('coverage');
const fired = new Set();
const terminal = model.terminal ?? (() => false);
const stops = (state) => { try { return Boolean(terminal(state)); } catch (error) { return cannotRead(`terminal threw on ${say(state)}: ${why(error)}`); } };

// Two notebooks the loop fills for the checks that run after it. tried: which values each step was run with, whether pre accepted them, and whether
// they were refused where the step could run (live: pre said yes to some value of the list in that state). A value refused in a state where pre refuses
// every value was refused because of the state, and says nothing about the value. kept: some of the transitions each step made, the state before it,
// the value and the state after it.
const tried = new Map();
const kept = new Map();
const noteTried = (action, param, allowed, live) => {
  const book = tried.get(action.name) ?? new Map();
  tried.set(action.name, book);
  const key = canon(param);
  const row = book.get(key) ?? { value: param, allowed: false, refused: false, live: false };
  if (allowed) row.allowed = true; else if (live) row.refused = true;
  if (live) row.live = true;
  book.set(key, row);
};
const keep = (action, at, param, next) => {
  if (!fielded) return;
  const book = kept.get(action.name) ?? { total: 0, list: [] };
  kept.set(action.name, book);
  book.total += 1;
  if (book.list.length < MAX_PINS) book.list.push({ at, param, next });
};

for (let i = 0; i < states.length; i += 1) {
  let state = states[i];
  if ((i & 15) === 0) progress(() => 'visited ' + i + ' of the ' + states.length + ' states found so far, ' + transitions + ' transitions');
  for (const invariant of model.invariants ?? []) {
    const entry = register('inv:' + invariant.name);
    entry.count += 1;
    const bad = invariantBad(invariant, state);
    if (bad) fail('inv:' + invariant.name, bad, i);
  }
  if (depths[i] >= MAX_DEPTH) { truncated = true; stoppedBy.add('depth'); continue; }
  let enabledCount = 0;
  for (const action of model.actions) {
    const guard = register('guard:' + action.name);
    let list = [undefined];
    if (action.params) {
      try { list = action.params(state); } catch (error) { cannotRead(`the step ${action.name}: params threw on ${say(state)}: ${why(error)}`); }
      if (!Array.isArray(list)) cannotRead(`the step ${action.name}: params returns a list of values, and it returned ${say(list)} on ${say(state)}`);
    }
    // pre answers for every value of the list before any of them is run. The step can run in this state when pre says yes to some value (live),
    // and only then does a refusal of another value say something about that value.
    const answers = list.map((param) => {
      try { return Boolean(action.pre(state, param)); } catch (error) { return cannotRead(`the step ${action.name}: pre threw on ${say(state)}${param === undefined ? '' : ` with ${say(param)}`}: ${why(error)}`); }
    });
    const live = answers.some(Boolean);
    for (const [at, param] of list.entries()) {
      const label = labelOf(action, param);
      const allowed = answers[at];
      // values and pinned ask about the model's own states. A state that exists only because the code accepted a forbidden step would give
      // them values and transitions the model never meant.
      if (action.params && !off[i]) noteTried(action, param, allowed, live);
      if (allowed) {
        enabledCount += 1;
        let next;
        try {
          next = action.apply(state, param);
        } catch (error) {
          fail('guard:' + action.name, 'the model allows ' + label + ' but the implementation refused it: ' + why(error), i, label);
          continue;
        }
        fired.add(action.name);
        if (!isState(next)) {
          fail('post:' + action.name, label + ' returned ' + say(next) + ', and that is not a state' + (fielded ? ' (an object with fields)' : ''), i, label);
          continue;
        }
        guard.count += 1;
        if (canon(state) !== keys[i]) {
          fail('pure', label + ' changed the state it was given. Return a new state and leave the old one alone', i, label);
          states[i] = JSON.parse(keys[i]);
          state = states[i];
        }
        const post = register('post:' + action.name);
        post.count += 1;
        const bad = firstBad(action.post, state, next, param);
        if (bad) fail('post:' + action.name, bad, i, label);
        const target = discover(next, i, label);
        transitions += 1;
        if (target !== -1) out[i].push([label, target]);
        if (!off[i]) keep(action, i, param, next);
      } else if (action.refuses !== false) {
        // How the model wants a refusal to look: an error, the state back as it was, or either one.
        const style = refusalOf(action);
        let applied = null;
        let raised = false;
        try {
          applied = action.apply(state, param);
        } catch {
          raised = true;
        }
        if (canon(state) !== keys[i]) {
          fail('pure', label + ' changed the state it was given although the model refuses it. Return a new state and leave the old one alone', i, label);
          states[i] = JSON.parse(keys[i]);
          state = states[i];
        }
        if (raised) {
          if (style === 'unchanged') fail('guard:' + action.name, 'the model forbids ' + label + ' and expects the state back as it was, but the implementation raised an error', i, label);
          else guard.count += 1;
          continue;
        }
        if (!isState(applied)) {
          fail('guard:' + action.name, 'the model forbids ' + label + ' but the implementation returned ' + say(applied) + ' instead of refusing it, and that is not a state', i, label);
          continue;
        }
        if (canon(applied) === keys[i]) {
          if (style === 'throw') fail('guard:' + action.name, 'the model forbids ' + label + ' and expects an error, but the implementation returned the state unchanged', i, label);
          else guard.count += 1;
        } else {
          fail('guard:' + action.name, 'the model forbids ' + label + ' but the implementation accepted it and changed the state to ' + say(applied), i, label);
          // What the code really does is reachable too, so the invariants judge it. A step the code accepts and the spec forbids is marked with a !.
          const target = discover(applied, i, '!' + label);
          transitions += 1;
          if (target !== -1) out[i].push(['!' + label, target]);
        }
      }
    }
  }
  if (enabledCount === 0 && !stops(state)) fail('deadlock', 'no step is possible and the model does not call this a stopping point', i);
}

const exhaustive = !truncated;
const never = model.actions.filter((action) => !fired.has(action.name) && action.optional !== true).map((action) => action.name);
if (never.length && exhaustive) fail('coverage', 'these steps were never possible in any reachable state: ' + never.join(', ') + '. Check the model, or mark one optional', null);

// values:<step>. A guard is only checked against a value somebody tried, so the list of values is itself checked. A step that is only
// ever tried with 1 to 3 cannot tell a deleted guard from a kept one. Zero, a negative, a fraction and a value past each limit are asked for.
function checkValues(action) {
  const entry = register('values:' + action.name);
  const rows = [...(tried.get(action.name)?.values() ?? [])];
  if (rows.length === 0) { entry.note = 'no value was tried'; return; }
  const shown = say(rows.map((row) => row.value));
  if (action.leavesOut !== undefined) { entry.note = 'tried ' + shown + '. Some kinds of value are left out on purpose: ' + action.leavesOut; return; }
  // A value counts where the step can run. In a state where pre refuses every value the refusal comes from the state, so a fraction that was only
  // offered there never reached the guard that tells a whole number from a fraction.
  const live = rows.filter((row) => row.live);
  if (live.length === 0) { entry.note = 'tried ' + shown + ', but in no state could the step run, so no guard was asked about any of it'; return; }
  // Zero, a negative and a fraction are asked of a step on numbers. A value that is not a number and that the model refuses (a null, an undefined, a word)
  // is a probe of the type test: it is left out of the question and does not switch it off, so a list of 1, 2, 3 and null is asked for the same kinds as
  // a list of 1, 2 and 3. A step that the model lets take a value that is not a number is not a step on numbers. A list with no number in it is one of those,
  // because in a state where the step can run the model accepts some value of the list.
  if (live.some((row) => row.allowed && typeof row.value !== 'number')) { entry.note = 'tried ' + shown + '. They are not all numbers, so zero, a negative and a fraction are not asked for'; return; }
  const numeric = live.filter((row) => typeof row.value === 'number');
  const values = numeric.map((row) => row.value);
  const accepted = numeric.filter((row) => row.allowed).map((row) => row.value);
  const refused = numeric.filter((row) => row.refused).map((row) => row.value);
  const missing = [];
  const deadOnly = [];
  for (const [kind, is] of [['zero', (value) => value === 0], ['a negative', (value) => value < 0], ['a fraction', (value) => Number.isFinite(value) && !Number.isInteger(value)]]) {
    if (values.some((value) => is(value))) continue;
    missing.push(kind);
    if (rows.some((row) => !row.live && typeof row.value === 'number' && is(row.value))) deadOnly.push(kind);
  }
  if (accepted.length) {
    const least = Math.min(...accepted);
    const most = Math.max(...accepted);
    if (!refused.some((value) => value > most)) missing.push('a value above ' + most + ', the most the model allows');
    if (!refused.some((value) => value < least)) missing.push('a value below ' + least + ', the least the model allows');
  }
  if (missing.length) {
    const only = deadOnly.length ? ' where the step can run (' + english(deadOnly) + (deadOnly.length === 1 ? ' was' : ' were') + ' tried only in states where pre refuses every value, which asks no guard anything)' : '';
    fail('values:' + action.name, action.name + ' was tried with ' + shown + ' and the list is missing ' + english(missing) + only + '. A guard against a value nobody tried is never checked, so deleting it would pass. Add the values to params and let pre refuse them, or say why they cannot arrive with leavesOut', null);
    return;
  }
  entry.note = 'tried ' + shown;
}

// pinned:<step>. The value of a field after a step has to be said by a postcondition or an invariant. For every field that a step changed,
// other values are put in its place: the field's own values elsewhere in the model (at most 8 of them), one up and one down for a number, and
// the numbers and words that the postconditions of this step and the invariants write out, since a value the spec names is the one most
// likely to be let through. If one of them passes every postcondition and every invariant, nothing pins the field, and a defect that sets it
// wrongly cannot be seen. It is a sample: a value that is in none of those places is not asked about.
const POOL = 8;
const pool = new Map();
const poolCut = new Set(); // the fields that have more values in the model than the pool took
if (fielded) {
  for (const [at, state] of states.entries()) {
    if (off[at]) continue;
    for (const [field, value] of Object.entries(state)) {
      const book = pool.get(field) ?? new Map();
      pool.set(field, book);
      const key = canon(value);
      if (book.size < POOL) book.set(key, value);
      else if (!book.has(key)) poolCut.add(field);
    }
  }
}
const literalsOf = (fn) => {
  const found = { numbers: [], words: [] };
  let source;
  try { source = String(fn); } catch { return found; }
  for (const match of source.matchAll(/(?<![\w.$])\d+(?:\.\d+)?(?:[eE][+-]?\d+)?(?![\w$])/g)) found.numbers.push(Number(match[0]));
  for (const match of source.matchAll(/'((?:[^'\\\n]|\\.)*)'|"((?:[^"\\\n]|\\.)*)"/g)) found.words.push(match[1] ?? match[2]);
  return found;
};
const namedBy = (functions) => {
  const named = { numbers: new Set(), words: new Set() };
  for (const fn of functions) {
    const found = literalsOf(fn);
    for (const number of found.numbers) named.numbers.add(number);
    for (const word of found.words) named.words.add(word);
  }
  return named;
};
const invariantNames = namedBy((model.invariants ?? []).map((invariant) => invariant.holds));
function others(field, actual, named) {
  const list = new Map(pool.get(field) ?? []);
  const add = (value) => list.set(canon(value), value);
  if (typeof actual === 'number' && Number.isFinite(actual)) { add(actual + 1); add(actual - 1); for (const number of named.numbers) add(number); for (const number of invariantNames.numbers) add(number); }
  if (typeof actual === 'string') { for (const word of named.words) add(word); for (const word of invariantNames.words) add(word); }
  list.delete(canon(actual));
  return [...list.values()];
}
// A result is noticed when a postcondition of the step or an invariant says no, or throws.
function noticed(action, before, after, param) {
  if (firstBad(action.post, before, after, param)) return true;
  return (model.invariants ?? []).some((invariant) => invariantBad(invariant, after));
}
function checkPinned(action) {
  const entry = register('pinned:' + action.name);
  const reason = action.pinned ?? model.pinned;
  if (reason !== undefined) { entry.note = 'left out on purpose: ' + reason; return; }
  const book = kept.get(action.name);
  if (!book) { entry.note = 'the step never ran, so no field was asked about'; return; }
  const free = action.free ?? {};
  const named = namedBy([action.post ?? []].flat());
  const asked = new Set();
  const loose = new Map();
  let rejected = 0;
  let most = 0; // the most other values any one field was asked about
  let done = 0;
  for (const { at, param, next } of book.list) {
    const before = states[at];
    done += 1;
    if ((done & 7) === 0) progress(() => 'asking which fields ' + action.name + ' pins, ' + done + ' of ' + book.list.length + ' transitions');
    // A result that a postcondition or an invariant already rejects is reported by that check. Putting another value in it says nothing more.
    if (noticed(action, before, next, param)) { rejected += 1; continue; }
    for (const field of new Set([...Object.keys(before), ...Object.keys(next)])) {
      if (canon(before[field]) === canon(next[field]) || Object.hasOwn(free, field)) continue;
      asked.add(field);
      if (loose.has(field)) continue;
      const alternatives = others(field, next[field], named);
      most = Math.max(most, alternatives.length);
      for (const other of alternatives) {
        if (!noticed(action, before, { ...next, [field]: structuredClone(other) }, param)) {
          loose.set(field, { at, label: labelOf(action, param), was: next[field], other });
          break;
        }
      }
    }
  }
  if (loose.size) {
    const found = [...loose];
    const shown = found.slice(0, 3);
    const names = english(shown.map(([field]) => field)) + (found.length > 3 ? ' and ' + (found.length - 3) + (found.length === 4 ? ' more field' : ' more fields') : '');
    const detail = shown.map(([field, at]) => 'after ' + at.label + ' ' + field + ' is ' + say(at.was) + ' and ' + say(at.other) + ' would pass too').join('; ');
    fail('pinned:' + action.name, 'nothing says what ' + names + (found.length === 1 ? ' is' : ' are') + ' after ' + action.name + ': ' + detail + '. Add a postcondition clause for ' + (found.length === 1 ? 'it' : 'them') + ', name the field under free with the reason, or write pinned on the step when all it does is build the input that the invariants judge', shown[0][1].at, shown[0][1].label);
    return;
  }
  const where = book.total > book.list.length ? ' on ' + book.list.length + ' of ' + book.total + ' transitions' : '';
  // Said on every pass, because a pass here is a sample. The values of a field that the model holds more of than the pool does are said to be cut.
  const cut = [...asked].filter((field) => poolCut.has(field));
  const sample = '. Each was asked against up to ' + most + ' other values, a sample and not a proof' + (cut.length ? ', and the model holds more values of ' + english(cut) + ' than the ' + POOL + ' it was asked with' : '');
  entry.note = asked.size ? [...asked].join(', ') + ' pinned' + where + sample : rejected ? 'every transition was already rejected by a postcondition or an invariant, so no field was asked about' : 'the step changes no field';
}
if (fielded) for (const action of model.actions) checkPinned(action);
for (const action of model.actions) if (action.params) checkValues(action);

// Liveness. Strong fairness: a run that avoids to forever must end in a closed set of states that all avoid to.
function components(allowed) {
  const index = new Array(states.length).fill(-1);
  const low = new Array(states.length).fill(0);
  const onStack = new Array(states.length).fill(false);
  const comp = new Array(states.length).fill(-1);
  const stack = [];
  const comps = [];
  let counter = 0;
  for (let root = 0; root < states.length; root += 1) {
    if (!allowed(root) || index[root] !== -1) continue;
    index[root] = low[root] = counter; counter += 1;
    stack.push(root);
    onStack[root] = true;
    const work = [[root, 0]];
    while (work.length) {
      const frame = work[work.length - 1];
      const v = frame[0];
      if (frame[1] < out[v].length) {
        const w = out[v][frame[1]][1];
        frame[1] += 1;
        if (!allowed(w)) continue;
        if (index[w] === -1) {
          index[w] = low[w] = counter; counter += 1;
          stack.push(w);
          onStack[w] = true;
          work.push([w, 0]);
        } else if (onStack[w]) low[v] = Math.min(low[v], index[w]);
      } else {
        work.pop();
        if (work.length) { const u = work[work.length - 1][0]; low[u] = Math.min(low[u], low[v]); }
        if (low[v] === index[v]) {
          const members = [];
          let w;
          do { w = stack.pop(); onStack[w] = false; comp[w] = comps.length; members.push(w); } while (w !== v);
          comps.push(members);
        }
      }
    }
  }
  return { comp, comps };
}

const reverse = states.map(() => []);
states.forEach((_, i) => { for (const [, j] of out[i]) if (j >= 0) reverse[j].push(i); });
let fullGraph = null;

function checkLiveness(property) {
  const name = 'live:' + property.name;
  const entry = register(name);
  if (!exhaustive) { entry.ok = false; entry.message = 'not decided. The exploration stopped at a bound, so a state that looks stuck may only be unexplored. Raise MAX_STATES and MAX_DEPTH, or shrink the model'; entry.labels = []; entry.at = null; return; }
  const asked = (which, state) => {
    try { return Boolean(property[which](state)); } catch (error) { return cannotRead(`the liveness property ${property.name}: ${which} threw on ${say(state)}: ${why(error)}`); }
  };
  const goal = states.map((state) => asked('to', state));
  const from = states.map((state) => asked('from', state));
  const starts = from.map((isFrom, i) => isFrom && !goal[i]);
  const count = from.filter(Boolean).length;
  entry.count = count;
  if (count === 0) { entry.ok = false; entry.message = 'vacuous. No reachable state satisfies from, so nothing was checked'; entry.labels = []; entry.at = null; return; }
  const seeds = new Set();
  if ((property.fairness ?? 'strong') === 'strong') {
    fullGraph ??= components(() => true);
    fullGraph.comps.forEach((members, id) => {
      const closed = members.every((v) => out[v].every(([, w]) => fullGraph.comp[w] === id));
      if (closed && members.every((v) => !goal[v])) for (const v of members) seeds.add(v);
    });
  } else {
    const { comps } = components((v) => !goal[v]);
    comps.forEach((members) => {
      const loops = members.length > 1 || out[members[0]].some(([, w]) => w === members[0]);
      if (loops) for (const v of members) seeds.add(v);
    });
    states.forEach((_, v) => { if (!goal[v] && out[v].length === 0) seeds.add(v); });
  }
  // Every state that can reach a seed without passing through to.
  const doomed = new Set(seeds);
  const queue = [...seeds];
  while (queue.length) {
    const v = queue.shift();
    for (const u of reverse[v]) if (!goal[u] && !doomed.has(u)) { doomed.add(u); queue.push(u); }
  }
  const bad = starts.findIndex((isStart, i) => isStart && doomed.has(i));
  if (bad === -1) return;
  // The way from the bad state into the trap, staying away from to.
  const via = new Map([[bad, null]]);
  const walk = [bad];
  let trapped = seeds.has(bad) ? bad : -1;
  for (let at = 0; at < walk.length && trapped === -1; at += 1) {
    for (const [label, w] of out[walk[at]]) {
      if (goal[w] || via.has(w)) continue;
      via.set(w, [walk[at], label]);
      walk.push(w);
      if (seeds.has(w)) { trapped = w; break; }
    }
  }
  const tail = [];
  for (let at = trapped; via.get(at); at = via.get(at)[0]) tail.unshift(via.get(at)[1]);
  entry.ok = false;
  entry.message = 'from ' + say(states[bad]) + ' the run can stay away from to forever. It gets stuck at ' + say(states[trapped]);
  entry.labels = [...pathTo(bad), ...tail];
  entry.at = trapped;
}
for (const property of model.liveness ?? []) checkLiveness(property);

const level = exhaustive ? 'exhaustive' : 'bounded';
const deepest = depths.reduce((most, depth) => Math.max(most, depth), 0);
const describe = (name, entry) => {
  if (!entry.ok) {
    const trace = entry.labels?.length ? ' Steps: ' + entry.labels.join(', ') + '.' : '';
    const more = entry.more ? ' (and ' + entry.more + ' more)' : '';
    return entry.message + more + '.' + trace;
  }
  if (name.startsWith('inv:')) return entry.count + ' states checked, ' + level;
  if (name.startsWith('guard:')) {
    const style = refusalOf(model.actions.find((action) => 'guard:' + action.name === name));
    const how = style === 'throw' ? ', every refusal an error' : style === 'unchanged' ? ', every refusal the state back as it was' : '';
    return entry.count + ' enabled and refused cases agree with the implementation' + how + ', ' + level;
  }
  if (name.startsWith('post:')) return entry.count + ' transitions checked, ' + level;
  if (name.startsWith('values:') || name.startsWith('pinned:')) return entry.note ?? 'ok';
  if (name === 'pure') return 'no apply changed its input';
  if (name === 'deadlock') return 'every state has a step or is a stopping point, ' + level;
  if (name === 'coverage') return exhaustive ? 'every step was possible somewhere, ' + fired.size + ' of ' + model.actions.length : fired.size + ' of ' + model.actions.length + ' steps reached so far. Not decided on a bounded search';
  if (name.startsWith('live:')) return 'holds from ' + entry.count + ' states under ' + ((model.liveness.find((p) => 'live:' + p.name === name).fairness ?? 'strong')) + ' fairness, exhaustive';
  return 'ok';
};
// pinned asks about a sample of values, so its level is sampled in a search that is exhaustive, and bounded in one that is not.
const levelOf = (name) => (name.startsWith('live:') ? level : !exhaustive ? 'bounded' : name.startsWith('pinned:') ? 'sampled' : level);
const checks = [...results].map(([name, entry]) => ({ name, ok: entry.ok, level: levelOf(name), detail: describe(name, entry) }));

// Every opt-out is printed with its reason, next to the assumptions, so a reader sees what the model chose not to be asked.
const optOuts = [];
if (model.pinned !== undefined) optOuts.push('the model is not asked which fields its steps pin: ' + model.pinned);
for (const action of model.actions) {
  if (action.pinned !== undefined) optOuts.push(action.name + ' is not asked which fields it pins: ' + action.pinned);
  if (action.leavesOut !== undefined) optOuts.push(action.name + ' is not tried with every kind of value: ' + action.leavesOut);
  for (const [field, why] of Object.entries(action.free ?? {})) optOuts.push(action.name + ' may set ' + field + ' to anything the invariants allow: ' + why);
  if (action.refuses === false) optOuts.push(action.name + ' is not checked for refusing what pre forbids');
}
const assumptions = [...(model.assumptions ?? []), ...optOuts];

// Which limit ended the search, in words. The first sentence of a bounded search always starts with "The exploration stopped".
const stoppedText = [];
if (stoppedBy.has('states') || stoppedBy.has('depth')) stoppedText.push('The exploration stopped at ' + (Number.isFinite(MAX_DEPTH) ? MAX_STATES + ' states or depth ' + MAX_DEPTH : MAX_STATES + ' states') + '.');
if (stoppedBy.has('off-model')) stoppedText.push((stoppedText.length ? 'It also stopped' : 'The exploration stopped') + ' after following ' + MAX_OFF_MODEL + ' states that exist only because the code accepted a step the model forbids (MAX_OFF_MODEL).');

if (process.argv.includes('--json')) {
  console.log(JSON.stringify({ model: model.name, engine: ENGINE_VERSION, exhaustive, stoppedBy: [...stoppedBy], states: states.length, transitions, depth: deepest, assumptions, checks }, null, 2));
} else {
  console.log('Model ' + model.name + '. ' + states.length + ' states, ' + transitions + ' transitions, deepest path ' + deepest + '.');
  console.log(exhaustive
    ? 'Exhaustive. Every reachable state was visited, so a pass is a proof for this model and these bounds.'
    : 'BOUNDED. ' + stoppedText.join(' ') + ' A pass means nothing was found in what was visited, not a proof.');
  for (const line of assumptions) console.log('  assumes ' + line);
  for (const check of checks) console.log((check.ok ? 'pass' : 'FAIL') + '  ' + check.name + '. ' + check.detail);
}
process.exitCode = checks.every((check) => check.ok) ? 0 : 1;

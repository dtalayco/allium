// util.js holds the computation the heat map renders. Every value on
// the page comes from the northbound API bodies (docs/api.md) through
// the functions here, so the page and its tests read the same numbers.
// The functions are pure and take no globals, which is what makes
// them checkable under node without a browser.

// heatSteps is the cold-to-hot ramp, in order. A Link's heat is the
// utilization of its busier direction; a step's upTo is the exclusive
// upper bound of its range, so 0.25 is "low" and 0.2500001 is
// "medium". The last step's upTo is Infinity.
export const heatSteps = [
  { upTo: 0.05, cls: "h0", label: "quiet" },
  { upTo: 0.25, cls: "h1", label: "low" },
  { upTo: 0.6, cls: "h2", label: "medium" },
  { upTo: 0.9, cls: "h3", label: "high" },
  { upTo: Infinity, cls: "h4", label: "hot" },
];

// heatClass returns the step class for a utilization, or null when the
// utilization is null: null is "no data yet" and must never render as
// quiet.
export function heatClass(utilization) {
  if (utilization == null) return null;
  for (const step of heatSteps) {
    if (utilization < step.upTo) return step.cls;
  }
  return heatSteps.at(-1).cls;
}

// heatLabel is the word for a class, for the legend and the panel.
export function heatLabel(cls) {
  const step = heatSteps.find((s) => s.cls === cls);
  return step ? step.label : "no data";
}

// sentUtilization is a direction's sent utilization, or null. The
// API gives sent and received per direction; the map shows what the
// sending end counts, so a Link is never drawn from the far end's
// receipt of something it never says it sent.
export function sentUtilization(direction) {
  if (!direction || !direction.sent) return null;
  return direction.sent.utilization == null ? null : direction.sent.utilization;
}

// linkHeat reduces one /links entry to what the map draws: the heat
// of each direction and of the Link as a whole, which is the busier
// direction. All three utilizations are null when no direction has a
// sent utilization, so an all-null Link is no data, not quiet.
// valueBps is the bit rate of the direction that set value, so the
// edge label can show a number that is readable at lab scale instead
// of "0.0%".
export function linkHeat(link) {
  const abU = sentUtilization(link.a_to_b);
  const baU = sentUtilization(link.b_to_a);
  let abBps = link.a_to_b && link.a_to_b.sent ? link.a_to_b.sent.bps : null;
  let baBps = link.b_to_a && link.b_to_a.sent ? link.b_to_a.sent.bps : null;
  let value = null;
  let valueBps = null;
  if (abU != null && baU != null) {
    if (abU >= baU) { value = abU; valueBps = abBps; }
    else { value = baU; valueBps = baBps; }
  } else if (abU != null) { value = abU; valueBps = abBps; }
  else { value = baU; valueBps = baBps; }
  return { value, ab: abU, ba: baU, valueBps, cls: heatClass(value) };
}

// relativeClass assigns a heat class on a log scale between the
// quietest and the busiest direction currently carrying data. A ping
// stream on a 100 Gb/s link is 0.001% of the port, so the absolute
// ramp alone would show no motion at lab traffic; the relative ramp
// is a display scale, not a measurement — the panel and the edge
// label always show the absolute number, and the legend says which
// scale is coloring the map.
export function relativeClass(value, min, max) {
  if (value == null || min == null || max == null) return null;
  if (value <= 0 || min <= 0 || max < min) return null;
  const span = Math.log10(max / min);
  // A near-zero span means the moving Links are equally busy, and the
  // ratio of two tiny logs is floating-point noise that flips the
  // class on every event. A hard pin at one span threshold only moved
  // that flicker to the threshold (review round 1), so the rank
  // blends continuously toward the top of the range as the span
  // closes: an even set reads busiest, a set with spread reads its
  // rank, and no edge exists to flip on.
  const w = Math.min(1, Math.max(0, (SPAN_PIN - span) / SPAN_PIN));
  const raw = span <= 0 ? 1 : Math.log10(value / min) / span;
  const t = raw + (1 - raw) * w;
  if (t < 0.2) return "h0";
  if (t < 0.4) return "h1";
  if (t < 0.6) return "h2";
  if (t < 0.8) return "h3";
  return "h4";
}

// SPAN_PIN is the span, in decades, under which the rank blends toward
// the top of the live range. At span 0 (an even or lone moving set)
// the blend is complete and every mover reads busiest; at span SPAN_PIN
// and above the blend is gone and the rank is the plain log ratio.
const SPAN_PIN = 0.3;

// A direction counts as "moving" only at or above this bit rate. Below
// it the fabric is at its LLDP/BGP background and a relative scale
// would rank noise: with nothing above the floor the scale has no
// bounds and every Link reads quiet, which is the honest picture.
// 5 kb/s, not 1: the lab's measured idle background peaks at 958 b/s
// across all 12 uplink ends (review round 2, F5), and one more BGP
// neighbor would push 1 kb/s over — a lone Link at 1.05 kb/s would
// then be the whole moving set and read busiest, the opposite of
// "the rest of the fabric stays still". It matches the "moving"
// threshold demo.sh reports.
export const MOVING_FLOOR_BPS = 5000;

// heatBounds returns [min, max] sent utilization over every direction
// that is moving (at or above MOVING_FLOOR_BPS), or [null, null] when
// nothing is moving. The bounds are recomputed per event, so the scale
// tracks the fabric.
export function heatBounds(links) {
  let min = null, max = null;
  for (const l of links || []) {
    for (const d of [l.a_to_b, l.b_to_a]) {
      const sent = d && d.sent;
      if (!sent || sent.bps == null || sent.bps < MOVING_FLOOR_BPS) continue;
      const u = sentUtilization(d);
      if (u == null || u <= 0) continue;
      if (min == null || u < min) min = u;
      if (max == null || u > max) max = u;
    }
  }
  return [min, max];
}

// foldBounds widens a relative scale's bounds with the utilizations of
// wires outside the /links set — the host attachment wires, colored by
// their switch port's counters (issue #53) — so one moving set ranks
// fabric Links and attachment wires together. Callers pass only the
// utils of moving wires; the floor filter already happened there, as
// heatBounds applies it inside.
export function foldBounds(bounds, utils) {
  let [min, max] = bounds || [null, null];
  for (const u of utils || []) {
    if (u == null || u <= 0) continue;
    if (min == null || u < min) min = u;
    if (max == null || u > max) max = u;
  }
  return [min, max];
}

// linkKey is the map's identity for a Link, from its two ends. It is
// the same key the webmesh patch panel uses (device:port pairs, the
// lower end first), so a flapped Link is findable on the page.
// dirMark reads which way the rate label's arrow points, from the two
// directions' rates and the moving floor: "both" when both directions
// move and are within 2x of each other, "ab" or "ba" for the moving
// direction, null when nothing moves (the rate stays, the arrow goes).
export function dirMark(abBps, baBps, floor = MOVING_FLOOR_BPS) {
  const abUp = abBps != null && abBps >= floor;
  const baUp = baBps != null && baBps >= floor;
  if (abUp && baUp) {
    const hot = Math.max(abBps, baBps);
    const cold = Math.min(abBps, baBps);
    if (cold > 0 && hot / cold <= 2) return "both";
    return abBps >= baBps ? "ab" : "ba";
  }
  if (abUp) return "ab";
  if (baUp) return "ba";
  return null;
}

// relativeMovingClass is the relative rank of a moving Link with the
// quietest step raised one: moving Links color low to hot (h1 to h4),
// so the quietest thing that moves still reads as moving, and h0 is
// left for the Links that are not. A set with no spread keeps its mid
// pin (see relativeClass).
export function relativeMovingClass(value, lo, hi) {
  const cls = relativeClass(value, lo, hi);
  return cls === "h0" ? "h1" : cls;
}

// unitId is a unit's edge id: the bundle key for a bundle, the Link
// key for a single Link. Ghosts and Intended Links key by Link.
export function unitId(u) {
  return u.members ? u.key : linkKey(u);
}

// The page's state and display, pulled out of app.js so the property
// check runs the same code the screen does. These are pure: they take
// the page's held data and return what the page would hold or draw,
// and never touch the DOM. The screen half in app.js is these
// functions with rendering on the end, so there is no second source
// of truth in the browser.

// eventSeq is the page's sequence rule. An event is applied when its
// seq is newer than the pass the page last showed, or when either side
// has no seq yet (the first paint may predate seq). Same-seq events
// are applied: within a pass the rates event is newer data than the
// topology event, not a stale one. An older seq is refused and the
// page keeps what it shows.
export function eventSeq(pageSeq, bodySeq) {
  if (bodySeq != null && pageSeq >= 0 && bodySeq < pageSeq) {
    return { apply: false, seq: pageSeq };
  }
  return { apply: true, seq: bodySeq != null ? bodySeq : pageSeq };
}

// applyBody is the data half of applying an event or a first paint: it
// normalizes the two event shapes (a rates event carries links as an
// array; a topology event carries the /links body and the /diff body),
// applies the sequence rule, and returns what the page would hold. An
// unapplied body leaves the page exactly as it was.
export function applyBody(pageSeq, raw, prevDiff) {
  if (!raw) return { applied: false, seq: pageSeq, body: null };
  let body;
  if (Array.isArray(raw.links)) {
    body = {
      seq: raw.seq,
      polled_at: raw.polled_at,
      rates_at: raw.rates_at,
      links: raw.links,
      diff: raw.diff,
    };
  } else if (raw.links && typeof raw.links === "object" && Array.isArray(raw.links.links)) {
    body = {
      seq: raw.seq != null ? raw.seq : raw.links.seq,
      polled_at: raw.polled_at || raw.links.polled_at,
      rates_at: raw.rates_at,
      links: raw.links.links,
      diff: raw.diff,
    };
  } else {
    return { applied: false, seq: pageSeq, body: null };
  }
  const r = eventSeq(pageSeq, body.seq);
  if (!r.apply) return { applied: false, seq: pageSeq, body: null };
  body.diff = body.diff != null ? body.diff : prevDiff;
  return { applied: true, seq: r.seq, body };
}

// edgeDisplay is what the map draws for one unit, from the units it
// renders, the diff and the scale: the heat class for its color, the
// bit rate its label shows, and whether it is a ghost (an Intended
// Link the diff says is not discovered: red, no rates, no numbers
// invented), whether the diff calls it wrong (down or miswired) or
// one-sided. This is the map's honesty core: a moving Link ranks low
// to hot on the relative scale, everything else reads the absolute
// ramp or the not-moving color, and a ghost carries no rate.
export function edgeDisplay(scale, units, diff, key, extraMoves) {
  // A discovered unit wins: renderStructure only draws a ghost for a
  // key that is not discovered, so a Link a stale diff still names is
  // red through unitState, not a ghost.
  const u = (units || []).find((x) => unitId(x) === key);
  const g = u ? null : (ghostLinks(diff) || []).find((x) => linkKey(x) === key);
  if (g) return { ghost: true, cls: null, labelBps: null, wrong: false, oneSided: false };
  if (!u) return { ghost: false, cls: null, labelBps: null, wrong: false, oneSided: false };
  const heat = linkHeat(u);
  // The relative scale ranks one moving set: the fabric's Links and
  // the attachment wires folded together (extraMoves, issue #53), so
  // a wire and a Link at the same share of their port read alike.
  const [lo, hi] =
    scale === "relative" ? foldBounds(heatBounds(units), extraMoves) : [null, null];
  const moving = heat.valueBps != null && heat.valueBps >= MOVING_FLOOR_BPS;
  // Relative: the moving set ranks low to hot; a Link that is measured
  // and quiet reads the not-moving color, so the map agrees with the
  // panel and with the legend's "not moving" swatch; a Link with no
  // utilization at all reads no-data, never quiet (review round 1).
  // Absolute is the ramp over the utilization, null included.
  const cls =
    scale === "absolute"
      ? heat.cls
      : moving
        ? relativeMovingClass(heat.value, lo, hi)
        : heat.value != null
          ? "h0"
          : null;
  const st = unitState(u, diff);
  return {
    ghost: false,
    cls,
    labelBps: heat.valueBps,
    wrong: st === "down" || st === "miswired",
    oneSided: st === "one-sided",
  };
}

// attachmentHeat reduces one host-facing switch port's rates to what
// the map draws for its attachment wire (issue #53): the busier
// direction's utilization and its bit rate, mirroring linkHeat over a
// Link's two directions. The utilization needs the port's speed, and
// host speeds stay optional: a port with no speed carries a bit rate
// but no utilization, and the wire then reads no data on the absolute
// ramp rather than a share of nothing.
export function attachmentHeat(rates) {
  if (!rates) return { value: null, valueBps: null, cls: null };
  const inB = rates.in_bps == null ? null : rates.in_bps;
  const outB = rates.out_bps == null ? null : rates.out_bps;
  let bps = null;
  if (inB != null && outB != null) bps = Math.max(inB, outB);
  else if (inB != null) bps = inB;
  else if (outB != null) bps = outB;
  const speed = rates.speed_bps;
  const value = bps != null && speed ? bps / speed : null;
  return { value, valueBps: bps, cls: heatClass(value) };
}

// attachmentDisplay colors one host attachment wire on the same ranks
// and with the same words edgeDisplay applies to a fabric Link:
// absolute is the ramp over the utilization; relative ranks the moving
// wires in the fabric's moving set (lo/hi folded over both, issue
// #53); a measured quiet wire reads the not-moving color; a wire with
// no rates or no speed reads no data, never quiet.
export function attachmentDisplay(rates, scale, lo, hi) {
  const heat = attachmentHeat(rates);
  const moving = heat.valueBps != null && heat.valueBps >= MOVING_FLOOR_BPS;
  const cls =
    scale === "absolute"
      ? heat.cls
      : moving
        ? relativeMovingClass(heat.value, lo, hi)
        : heat.value != null
          ? "h0"
          : null;
  return { cls, labelBps: heat.valueBps };
}

export function linkKey(link) {
  const a = link.a, b = link.b;
  const ka = a.device + ":" + a.name;
  const kb = b.device + ":" + b.name;
  return ka < kb ? ka + "<->" + kb : kb + "<->" + ka;
}

// bundleKey is the map's identity for parallel Links: the device
// pair, the lower name first. Unlike linkKey it names no Interfaces,
// so every Link between the same two Devices shares it.
export function bundleKey(devA, devB) {
  return devA < devB ? devA + "<->" + devB : devB + "<->" + devA;
}

// bundleLinks groups the discovered Links by device pair. A pair
// with one Link comes back as that Link; a pair with two or more
// comes back as a bundle: one entry with each direction's sent rate
// summed over the members, aligned by device (members may list
// either end first), and utilization summed when every member has a
// speed. A member without sent data leaves the direction null — the
// bundle says nothing it cannot back.
export function bundleLinks(links) {
  const groups = new Map();
  for (const l of links || []) {
    const k = bundleKey(l.a.device, l.b.device);
    if (!groups.has(k)) groups.set(k, []);
    groups.get(k).push(l);
  }
  const out = [];
  for (const [k, members] of groups) {
    if (members.length === 1) {
      out.push(members[0]);
      continue;
    }
    const [a, b] = k.split("<->");
    const dir = (fromDev) => {
      let bps = 0, pps = 0, util = 0, haveUtil = true;
      for (const m of members) {
        const d = m.a.device === fromDev ? m.a_to_b : m.b_to_a;
        const s = d && d.sent;
        if (!s || s.bps == null) return null;
        bps += s.bps;
        pps += s.pps || 0;
        if (s.utilization == null) haveUtil = false;
        else util += s.utilization;
      }
      return { sent: { bps, pps, utilization: haveUtil ? util : null } };
    };
    out.push({
      key: k, a: { device: a }, b: { device: b }, members,
      a_to_b: dir(a), b_to_a: dir(b),
    });
  }
  return out;
}

// unitState is linkState over a unit: a Link's own state, or the
// worst of the members' for a bundle — one down member makes the
// bundle wrong.
export function unitState(u, diff) {
  if (!u.members) return linkState(u, diff);
  const rank = { ok: 0, "one-sided": 1, unexpected: 2, miswired: 3, down: 4 };
  let worst = "ok";
  for (const m of u.members) {
    const s = linkState(m, diff);
    if (rank[s] > rank[worst]) worst = s;
  }
  return worst;
}

// linkState says what is wrong with a Link, from the diff body that
// the event stream carries: "down" when a discrepancy of kind down
// or miswired names it, "one-sided" when an inconsistency does,
// "unexpected" when a discrepancy of kind unexpected does, else
// "ok". The diff fields are checked most-severe first, and a healthy
// diff ({} and []) leaves every Link ok.
export function linkState(link, diff) {
  if (!diff) return "ok";
  const wanted = {
    a: { device: link.a.device, name: link.a.name },
    b: { device: link.b.device, name: link.b.name },
  };
  const namesIt = (l) =>
    (l.a && sameEnd(l.a, wanted.a) && sameEnd(l.b, wanted.b)) ||
    (l.a && sameEnd(l.a, wanted.b) && sameEnd(l.b, wanted.a));
  for (const d of diff.discrepancies || []) {
    if (d.kind === "down" || d.kind === "miswired") {
      if (d.intended && namesIt(d.intended)) return d.kind;
      if (d.discovered && namesIt(d.discovered)) return d.kind;
    }
    if (d.kind === "unexpected" && d.discovered && namesIt(d.discovered)) {
      return "unexpected";
    }
  }
  for (const i of diff.inconsistencies || []) {
    if (
      sameEnd(i.local, wanted.a) &&
      (sameEnd(i.remote, wanted.b) || sameEnd(i.remote, wanted.a))
    )
      return "one-sided";
    if (
      sameEnd(i.local, wanted.b) &&
      (sameEnd(i.remote, wanted.a) || sameEnd(i.remote, wanted.b))
    )
      return "one-sided";
  }
  return "ok";
}

function sameEnd(x, y) {
  return x && y && x.device === y.device && x.name === y.name;
}

// ghostLinks are the Intended Links the diff says are not where they
// should be: down, missing or miswired. The map draws them as red
// dashed edges from the discrepancy's intended ends, so a flap is
// visible on the map, not only in the status bar. A ghost has no
// rates: its ends carry no sent data, and none is invented.
export function ghostLinks(diff) {
  const out = [];
  for (const d of (diff && diff.discrepancies) || []) {
    if (d.kind !== "down" && d.kind !== "missing" && d.kind !== "miswired") continue;
    const a = d.intended && d.intended.a, b = d.intended && d.intended.b;
    if (!a || !b) continue;
    out.push({ a, b, kind: d.kind, detail: d.detail || "" });
  }
  return out;
}

// deviceProblem reduces a /devices entry to what the map draws on the
// node: "unreachable" with the reason, else "ok".
export function deviceProblem(device) {
  if (!device.reachable) return { state: "unreachable", detail: device.error || "" };
  return { state: "ok", detail: "" };
}

// fmtBits formats bits per second for the panel: "0 b/s", "958 kb/s",
// "1.21 Mb/s", "12.5 Gb/s". Below 1 kb/s it shows the exact bps, so a
// small but real rate is never flattened to zero.
export function fmtBits(bps) {
  if (bps == null) return "—";
  if (bps < 1000) return Math.round(bps) + " b/s";
  const units = [
    [1e12, "Tb/s"],
    [1e9, "Gb/s"],
    [1e6, "Mb/s"],
    [1e3, "kb/s"],
  ];
  for (const [div, name] of units) {
    if (bps >= div) {
      const v = bps / div;
      return (v >= 100 ? v.toFixed(0) : v >= 10 ? v.toFixed(1) : v.toFixed(2)) + " " + name;
    }
  }
  return Math.round(bps) + " b/s";
}

// fmtPct formats a utilization for the panel: "3%", "12.4%". Values
// at or above 1 render as-is, so a measurement over 100% is shown,
// not clamped: the map never invents a number the API did not give.
export function fmtPct(u) {
  if (u == null) return "—";
  const p = u * 100;
  // A small real utilization must not flatten to "0.0%" — the same
  // promise fmtBits keeps for rates (review round 2, F6). Below
  // 0.05% the number gets two significant figures: 8.3e-6 reads
  // "0.00083%", not zero. Zero stays zero: it is zero.
  if (p > 0 && p < 0.05) return p.toPrecision(2) + "%";
  return p.toFixed(1) + "%";
}

// fmtTime renders an RFC 3339 time as local wall time, "10:00:03.214",
// for the header clock. A time the parser rejects shows "—", never a
// thrown error, because one bad field must not kill the stream.
export function fmtTime(rfc3339) {
  if (!rfc3339) return "—";
  const d = new Date(rfc3339);
  if (isNaN(d.getTime())) return "—";
  const p = (n, w = 2) => String(n).padStart(w, "0");
  let s = p(d.getHours()) + ":" + p(d.getMinutes()) + ":" + p(d.getSeconds());
  if (d.getMilliseconds()) s += "." + p(d.getMilliseconds(), 3);
  return s;
}

// fabricLayout positions the devices of a spine-leaf fabric in the
// pixel space of the map stage: spines in a horizontal row at the
// top, leaves in a row below, and hosts in a row at the bottom, each
// below the leaf it is attached to. A device's row comes from its
// name (spine* on top, leaf* below it, a host with an attachment on
// the bottom row); a name that matches none of those goes in the
// middle row, so a fabric with different naming still lays out.
// Rows are sorted by name and spread evenly across the usable width.
// The result is a map from device name to {x, y}.
export function fabricLayout(devices, attachments, w, h) {
  const att = new Map();
  for (const a of attachments || []) att.set(a.device, a);
  const names = [...new Set(devices || [])].sort((x, y) => x.localeCompare(y, undefined, { numeric: true }));
  const row = {};
  const spines = names.filter((d) => d.startsWith("spine"));
  const leaves = names.filter((d) => d.startsWith("leaf"));
  const hosts = names.filter((d) => att.has(d));
  for (const d of spines) row[d] = 0;
  for (const d of leaves) row[d] = 1;
  for (const d of names) if (row[d] == null && !hosts.includes(d)) row[d] = 1;
  for (const d of hosts) row[d] = 2;
  const pos = {};
  const padX = Math.max(64, w * 0.055);
  // The drawing is capped and centered: on an ultrawide stage the
  // rows spread past 2300 px and the edges become long, thin,
  // low-contrast lines that lose the chosen look (review round 2,
  // F10). Beyond the cap the rows stay compact in the middle.
  const usable = Math.min(w - 2 * padX, 1400);
  const x0 = (w - usable) / 2;
  const yForRow = (r) => h * (r === 0 ? 0.24 : r === 1 ? 0.54 : 0.84);
  const spread = (list, y) => list.forEach((d, i) => {
    pos[d] = { x: x0 + usable * (i + 0.5) / list.length, y };
  });
  spread(names.filter((d) => row[d] === 0), yForRow(0));
  // The leaf row staggers when its slots are narrower than a glyph:
  // at 280–320 px four leaves in one row run their labels together
  // ("leaf1leaf2leaf3leaf4") and the spines' labels get clipped
  // (review round 2, F4). Alternating leaves drop 44 px; the hosts
  // still sit under their own leaf's x.
  const rowOne = names.filter((d) => row[d] === 1);
  const rowSlot = usable / Math.max(1, rowOne.length);
  const leafY = yForRow(1);
  rowOne.forEach((d, i) => {
    pos[d] = {
      x: x0 + usable * (i + 0.5) / rowOne.length,
      y: leafY + (rowSlot < 56 && i % 2 ? 44 : 0),
    };
  });
  // Hosts sit below their leaf; several on one leaf fan out around
  // it. A host whose leaf is not on the map falls back to an even
  // spread across the host row.
  const perLeaf = {};
  for (const host of names.filter((d) => row[d] === 2)) {
    const leaf = att.get(host).via.device;
    (perLeaf[leaf] = perLeaf[leaf] || []).push(host);
  }
  const leafNames = Object.keys(perLeaf);
  const hostY = yForRow(2);
  leafNames.forEach((leaf, li) => {
    const list = perLeaf[leaf];
    const cx = pos[leaf]
      ? pos[leaf].x
      : x0 + usable * (li + 0.5) / leafNames.length;
    // The fan must stay inside this leaf's slot: at phone widths a
    // fixed 56 px fan put a neighbour leaf's hosts into these labels,
    // and the row read "host32 host54" with half of them untappable
    // (review round 1, F3 — the two-host lab). When one row cannot
    // space the labels either, the hosts drop to two sub-rows under
    // their leaf, which the fit brings into view.
    const slot = usable / leafNames.length;
    let rows = 1;
    let gap = Math.min(56, (slot * 0.92) / list.length);
    // 40 px is the host glyph plus its label's slack: below it the
    // labels run together; above it one row reads.
    if (gap < 40) {
      rows = 2;
      gap = Math.min(56, (slot * 0.92) / Math.ceil(list.length / 2));
    }
    list.forEach((host, i) => {
      const r = rows === 1 ? 0 : i % 2;
      const inRow =
        rows === 1 ? list.length : list.filter((_, j) => j % 2 === r).length;
      let col = 0;
      for (let j = 0; j < i; j++) if (rows === 1 || j % 2 === r) col++;
      pos[host] = {
        x: cx + (col - (inRow - 1) / 2) * gap,
        // The sub-row pitch clears the glyph and its label: at 40 px
        // the first row's labels sat under the second row's glyphs
        // and read as cut in half (review round 2, F4).
        y: hostY + r * 56,
      };
    });
  });
  return pos;
}

// sparkSeries reduces a /history body's samples to the out rates the
// panel's sparkline draws: out_bps from each sample that has a rate,
// oldest first. Samples without a rate (the first after boot or a
// reset) are dropped, never zeroed — a gap the API has not filled is
// not a reading.
export function sparkSeries(samples) {
  const out = [];
  for (const s of samples || []) {
    if (s && s.rates && s.rates.out_bps != null) out.push(s.rates.out_bps);
  }
  return out;
}

// sparkPath turns a series of values into an SVG polyline points
// string over width x height: the first value sits on the left edge,
// the last on the right, the maximum at the top, and a 3-unit floor
// keeps an idle line on the axis. Fewer than two values give the
// empty string; the page then says "no samples yet" instead of
// drawing a line the API did not measure.
export function sparkPath(values, width = 236, height = 34) {
  const pts = (values || []).filter((v) => v != null && v > 0);
  if (pts.length < 2) return "";
  const max = Math.max(...pts);
  const floor = height - 3;
  return pts
    .map((v, i) => {
      const x = (width * i) / (pts.length - 1);
      const y = 3 + (1 - v / max) * (floor - 3);
      return x.toFixed(1) + "," + y.toFixed(1);
    })
    .join(" ");
}

// ---- Virtual Networks (M4) -----------------------------------------

// stepLine renders one plan step the way the controller's preview
// does (internal/vnet's Step.String), so the page and the API show
// the same words. A port is "device:name"; a step carries at most one
// of port, prefix and VLAN.
export function stepLine(step) {
  const d = step.device;
  const port = step.port && step.port.device ? step.port.device + ":" + step.port.name : null;
  switch (step.kind) {
    case "remove-address":
      return d + ": remove address " + step.prefix + " from " + port;
    case "create-vlan":
      return d + ": create VLAN " + step.vlan_id;
    case "add-member":
      return d + ": add " + port + " untagged to VLAN " + step.vlan_id;
    case "add-gateway":
      return d + ": give Vlan" + step.vlan_id + " the gateway " + step.prefix;
    case "remove-gateway":
      return d + ": remove gateway " + step.prefix + " from Vlan" + step.vlan_id;
    case "remove-member":
      return d + ": remove " + port + " from VLAN " + step.vlan_id;
    case "delete-vlan":
      return d + ": delete VLAN " + step.vlan_id;
    case "restore-address":
      return d + ": put address " + step.prefix + " back on " + port;
    default:
      return d + ": " + step.kind + " (unknown step)";
  }
}

// vnetStatusClass is the CSS class a Virtual Network's status wears:
// the palette says where the network stands at a glance.
export function vnetStatusClass(status) {
  switch (status) {
    case "pending": return "st-pending";
    case "applied": return "st-applied";
    case "partially-applied": return "st-partial";
    case "drifted": return "st-drifted";
    case "failed": return "st-failed";
    default: return "st-pending";
  }
}

// memberDevice returns the one Device all the members sit on, or null
// when they are spread over Devices or the list is empty: M4 holds a
// Virtual Network on one Device, so the create form derives the
// Device from the members it was given.
export function memberDevice(members) {
  if (!members || members.length === 0) return null;
  const d = members[0].device;
  for (const m of members) if (m.device !== d) return null;
  return d;
}

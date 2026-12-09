// The planted case for the heat map's shared computation: known
// rate/speed pairs (and a no-speed case) fed to the same functions
// the page renders with, checked for the exact percentage, direction
// handling and color class. Run with `node web/util.test.mjs`, or
// `make web-test`. It exits non-zero on the first mismatch and
// prints each check it passes.
import assert from "node:assert/strict";

import {
  heatClass, heatLabel, sentUtilization, linkHeat, linkKey, linkState,
  relativeClass, relativeMovingClass, heatBounds, fmtBits, fmtPct,
  sparkSeries, sparkPath, ghostLinks, fabricLayout, bundleLinks,
  unitState, dirMark, eventSeq, applyBody, edgeDisplay, unitId,
  stepLine, vnetStatusClass, memberDevice,
  attachmentHeat, attachmentDisplay, foldBounds,
} from "./util.js";

let n = 0;
function check(name, fn) {
  fn();
  n++;
  console.log("ok " + n + " - " + name);
}

// --- the known rate/speed pair -------------------------------------
// 958 400 bps on a 100 Gb/s port: the utilization the API gives, the
// percentage the panel prints, and the class the map draws.

check("known pair: utilization of 958400 bps on 100 Gb/s", () => {
  const u = 958400 / 100e9; // 9.584e-6
  assert.equal(u, 9.584e-6);
  // The planted case's percentage is the small-real-rate case: it
  // reads "0.00096%", never "0.0%" (review round 2, F6).
  assert.equal(fmtPct(u), "0.00096%");
});

check("known pair: color class for 9.584e-6 is h0 (quiet)", () => {
  assert.equal(heatClass(9.584e-6), "h0");
  assert.equal(heatLabel(heatClass(9.584e-6)), "quiet");
});

check("step boundaries are exclusive, in order", () => {
  assert.equal(heatClass(0.0499), "h0");
  assert.equal(heatClass(0.05), "h1");
  assert.equal(heatClass(0.2499), "h1");
  assert.equal(heatClass(0.25), "h2");
  assert.equal(heatClass(0.5999), "h2");
  assert.equal(heatClass(0.6), "h3");
  assert.equal(heatClass(0.8999), "h3");
  assert.equal(heatClass(0.9), "h4");
  assert.equal(heatClass(0.999), "h4");
});

// --- the no-speed case ----------------------------------------------

check("no speed: null utilization is no data, never quiet", () => {
  assert.equal(heatClass(null), null);
  assert.equal(heatLabel(null), "no data");
  assert.equal(
    sentUtilization({ sent: { bps: 958400, utilization: null } }), null);
});

// --- direction handling ----------------------------------------------
// The Link's heat is the busier direction, and the bit rate shown is
// that direction's own.

const link = {
  a: { device: "leaf1", name: "Ethernet0" },
  b: { device: "spine1", name: "Ethernet0" },
  a_to_b: { sent: { bps: 958400, pps: 10, utilization: 9.584e-6 } },
  b_to_a: { sent: { bps: 1200, pps: 0.2, utilization: 1.2e-8 } },
};

check("busier direction wins, with its own bps", () => {
  const h = linkHeat(link);
  assert.equal(h.ab, 9.584e-6);
  assert.equal(h.ba, 1.2e-8);
  assert.equal(h.value, 9.584e-6);
  assert.equal(h.valueBps, 958400);
  assert.equal(h.cls, "h0");
});

check("the other way round: b_to_a busier", () => {
  const h = linkHeat({ ...link, a_to_b: { sent: { bps: 1200, utilization: 1.2e-8 } }, b_to_a: { sent: { bps: 958400, utilization: 9.584e-6 } } });
  assert.equal(h.value, 9.584e-6);
  assert.equal(h.valueBps, 958400);
});

check("one direction only: the one that has data", () => {
  const h = linkHeat({ a: link.a, b: link.b, a_to_b: link.a_to_b, b_to_a: null });
  assert.equal(h.value, 9.584e-6);
  assert.equal(h.valueBps, 958400);
});

check("all-null Link: no data, not quiet", () => {
  const h = linkHeat({ a: link.a, b: link.b, a_to_b: null, b_to_a: null });
  assert.equal(h.value, null);
  assert.equal(h.valueBps, null);
  assert.equal(h.cls, null);
});

check("no-speed Link with bps: bps shown, class is no data", () => {
  const h = linkHeat({ a: link.a, b: link.b, a_to_b: { sent: { bps: 958400, utilization: null } }, b_to_a: null });
  assert.equal(h.value, null);
  assert.equal(h.cls, null);
});

// --- the key and the state -------------------------------------------

check("linkKey orders the lower end first, both ways", () => {
  assert.equal(linkKey(link), "leaf1:Ethernet0<->spine1:Ethernet0");
  assert.equal(linkKey({ a: link.b, b: link.a, a_to_b: null, b_to_a: null }), "leaf1:Ethernet0<->spine1:Ethernet0");
});

check("linkState: a down discrepancy names the Link", () => {
  const diff = { discrepancies: [{ kind: "down", discovered: { a: link.a, b: link.b } }] };
  assert.equal(linkState(link, diff), "down");
  // Reversed in the discrepancy, still the same Link.
  const rev = { discrepancies: [{ kind: "down", discovered: { a: link.b, b: link.a } }] };
  assert.equal(linkState(link, rev), "down");
  // A different Link is not named.
  const other = { discrepancies: [{ kind: "down", discovered: { a: { device: "leaf2", name: "Ethernet0" }, b: link.b } }] };
  assert.equal(linkState(link, other), "ok");
});

check("linkState: a one-sided inconsistency names the Link", () => {
  const diff = { inconsistencies: [{ kind: "one-sided", local: link.a, remote: link.b }] };
  assert.equal(linkState(link, diff), "one-sided");
});

check("linkState: an empty diff leaves every Link ok", () => {
  assert.equal(linkState(link, {}), "ok");
  assert.equal(linkState(link, null), "ok");
});

// --- ghost Links -----------------------------------------------------
// The map draws Intended Links the diff says are not discovered, from
// the discrepancy's intended ends. Only down, missing and miswired
// qualify; unexpected is already discovered and drawn as a normal Link.

check("ghostLinks: down, missing and miswired become ghosts", () => {
  const diff = { discrepancies: [
    { kind: "down", intended: { a: link.a, b: link.b } },
    { kind: "missing", intended: { a: { device: "leaf2", name: "Ethernet4" }, b: { device: "spine2", name: "Ethernet4" } } },
    { kind: "miswired", intended: { a: { device: "leaf3", name: "Ethernet0" }, b: { device: "spine1", name: "Ethernet8" } } },
    { kind: "unexpected", discovered: { a: link.a, b: link.b } },
  ] };
  const g = ghostLinks(diff);
  assert.equal(g.length, 3);
  assert.deepEqual(g.map((x) => x.kind), ["down", "missing", "miswired"]);
  assert.equal(linkKey(g[0]), "leaf1:Ethernet0<->spine1:Ethernet0");
});

check("ghostLinks: a discrepancy with no intended ends is not a ghost", () => {
  const diff = { discrepancies: [{ kind: "down", detail: "no ends" }] };
  assert.deepEqual(ghostLinks(diff), []);
  assert.deepEqual(ghostLinks(null), []);
  assert.deepEqual(ghostLinks({}), []);
});

// --- the relative scale ----------------------------------------------

// --- bundles: parallel Links between the same Devices ---------------
// The no-lab demo runs a two-Link bundle with a 70/30 split. These
// checks pin the grouping the map renders: one unit per device pair,
// directions aligned by device, rates summed, state the worst of the
// members'.

const bundleA = {
  a: { device: "leaf1", name: "Ethernet0" }, b: { device: "spine1", name: "Ethernet0" },
  a_to_b: { sent: { bps: 630000, pps: 45, utilization: 6.3e-6 } },
  b_to_a: { sent: { bps: 630000, pps: 45, utilization: 6.3e-6 } },
};
const bundleB = {
  // listed with the other end first: alignment is by device, not order
  a: { device: "spine1", name: "Ethernet4" }, b: { device: "leaf1", name: "Ethernet4" },
  a_to_b: { sent: { bps: 270000, pps: 19, utilization: 2.7e-6 } },
  b_to_a: { sent: { bps: 270000, pps: 19, utilization: 2.7e-6 } },
};
const bundleC = {
  a: { device: "leaf3", name: "Ethernet0" }, b: { device: "spine1", name: "Ethernet12" },
  a_to_b: { sent: { bps: 900000, pps: 64, utilization: 9e-6 } },
  b_to_a: { sent: { bps: 900000, pps: 64, utilization: 9e-6 } },
};

check("bundle: parallel Links group into one unit, summed by direction", () => {
  const units = bundleLinks([bundleA, bundleB, bundleC]);
  assert.equal(units.length, 2, "one unit per device pair");
  const b = units.find((u) => u.members);
  assert.ok(b, "the two leaf1<->spine1 Links group into a bundle");
  assert.equal(b.key, "leaf1<->spine1");
  assert.equal(b.a.device, "leaf1");
  assert.equal(b.b.device, "spine1");
  assert.equal(b.members.length, 2);
  assert.equal(b.a_to_b.sent.bps, 900000);
  assert.equal(b.b_to_a.sent.bps, 900000);
  assert.equal(b.a_to_b.sent.utilization, 9e-6);
  assert.equal(linkHeat(b).valueBps, 900000);
  assert.ok(units.find((u) => !u.members && u === bundleC), "a single Link passes through");
});

check("bundle: a member without sent data leaves the direction null", () => {
  const broken = { ...bundleB, b_to_a: { sent: null } };
  const units = bundleLinks([bundleA, broken]);
  const b = units.find((u) => u.members);
  // broken's leaf1->spine1 side is missing, so that direction says
  // nothing rather than sum what one of two members reports:
  assert.equal(b.a_to_b, null, "nothing the API does not back");
  assert.equal(b.b_to_a.sent.bps, 900000, "the other direction is complete");
});

check("bundle: a single Link is not a bundle", () => {
  const units = bundleLinks([bundleA]);
  assert.equal(units.length, 1);
  assert.equal(units[0], bundleA);
});

check("unitState: the worst member's state wins", () => {
  const units = bundleLinks([bundleA, bundleB]);
  const b = units.find((u) => u.members);
  assert.equal(unitState(b, null), "ok");
  const down = {
    discrepancies: [{
      kind: "down",
      intended: {
        a: { device: "leaf1", name: "Ethernet4" },
        b: { device: "spine1", name: "Ethernet4" },
      },
    }],
  };
  assert.equal(unitState(b, down), "down");
  const oneSided = {
    inconsistencies: [{
      kind: "one-sided",
      local: { device: "leaf1", name: "Ethernet0" },
      remote: { device: "spine1", name: "Ethernet0" },
    }],
  };
  assert.equal(unitState(b, oneSided), "one-sided");
  assert.equal(unitState(bundleA, down), "ok", "a Link outside the bundle is not affected");
});

// --- direction mark: which way the rate label's arrow points ------
// dirMark is the pure half of the label's direction arrow; the
// geometry (up/down vs left/right) is applied in web/app.js.

check("dirMark: both directions moving within 2x -> both", () => {
  assert.equal(dirMark(858000, 858000), "both");
  assert.equal(dirMark(600000, 300000), "both", "exactly 2x is still comparable");
  assert.equal(dirMark(600000, 299999), "ab", "over 2x names the hotter direction");
});

check("dirMark: one direction moving -> its direction", () => {
  assert.equal(dirMark(500000, 100), "ab");
  assert.equal(dirMark(100, 500000), "ba");
  assert.equal(dirMark(500000, null), "ab", "a missing direction cannot move");
});

check("dirMark: nothing over the moving floor -> null", () => {
  assert.equal(dirMark(4999, 4999), null);
  assert.equal(dirMark(null, null), null);
  assert.equal(dirMark(5000, 1), "ab", "the floor itself counts as moving");
});

check("relative: quietest h0, busiest h4, mid of a 100x range h2", () => {
  assert.equal(relativeClass(1e-6, 1e-6, 1e-4), "h0");
  assert.equal(relativeClass(1e-4, 1e-6, 1e-4), "h4");
  assert.equal(relativeClass(1e-5, 1e-6, 1e-4), "h2");
});

check("relativeMovingClass: the moving set colors low to hot, h0 stays not-moving", () => {
  assert.equal(relativeMovingClass(1e-6, 1e-6, 1e-4), "h1", "the quietest moving Link is low, not the not-moving color");
  assert.equal(relativeMovingClass(1e-4, 1e-6, 1e-4), "h4");
  assert.equal(relativeMovingClass(1e-5, 1e-6, 1e-4), "h2");
  assert.equal(relativeMovingClass(1e-6, 1e-6, 1e-6), "h4", "a lone moving Link reads busiest");
});

check("relative: one moving Link reads busiest, not a port-speed claim", () => {
  // An even or lone set has no span to rank on: the blend completes
  // and the mover reads the top of the LIVE range — busiest of what
  // moves now. The label and the panel always show absolute numbers,
  // so nothing claims 90%+ of port speed.
  assert.equal(relativeClass(1e-4, 1e-4, 1e-4), "h4");
});

check("relative: equally busy Links (span under 2x) all read busiest", () => {
  // The lab runs two equal uplinks: the log span is near zero, and
  // raw ranks would be floating-point noise that flips on every
  // event. The blend completes as the span closes, so an even set
  // reads one class — the top of the live range — and a real spread
  // still ranks.
  const min = 9.6e-5, mid = 1.0e-4, max = 1.005e-4; // ~1% spread
  assert.equal(relativeClass(min, min, max), "h4");
  assert.equal(relativeClass(mid, min, max), "h4");
  assert.equal(relativeClass(max, min, max), "h4");
  assert.equal(relativeClass(2e-4, 1e-4, 2e-4), "h4"); // 2x ranks
  assert.equal(relativeClass(1e-4, 1e-4, 2e-4), "h0");
});

check("relative: the blend has no threshold to flip on", () => {
  // The same quiet mover on both sides of the old span-0.3 hard pin:
  // continuous across the boundary where the pin used to flicker.
  const a = relativeClass(1e-5, 1e-5, 1.99e-5);
  const b = relativeClass(1e-5, 1e-5, 2.0e-5);
  assert.equal(a, b, "the quieter mover reads the same class either side of the boundary");
  assert.equal(a, "h0");
  // And the blend completes at an even set: every mover reads busiest.
  assert.equal(relativeClass(1e-6, 1e-6, 1.05e-6), "h4");
});

check("relative: nulls and zeros give no class", () => {
  assert.equal(relativeClass(null, 1e-6, 1e-4), null);
  assert.equal(relativeClass(1e-5, null, 1e-4), null);
  assert.equal(relativeClass(0, 1e-6, 1e-4), null);
});

check("heatBounds over a body: min and max of moving sent utilizations", () => {
  const body = [
    link, // a_to_b 958400 bps moves; b_to_a 1200 bps is under the 5 kb/s floor
    { a: link.b, b: link.a, a_to_b: { sent: { bps: 1000000, utilization: 1e-4 } }, b_to_a: null },
    { a: link.a, b: link.b, a_to_b: null, b_to_a: { sent: { utilization: null } } },
  ];
  assert.deepEqual(heatBounds(body), [9.584e-6, 1e-4]);
  assert.deepEqual(heatBounds([]), [null, null]);
});

check("heatBounds: below the floor a Link is not moving", () => {
  // Background-level traffic, under the 5 kb/s floor: no bounds, so the
  // relative scale has nothing to rank and the fabric reads quiet.
  const quiet = [
    { a: link.a, b: link.b, a_to_b: { sent: { bps: 500, utilization: 0.5 } }, b_to_a: { sent: { bps: 120, utilization: 0.2 } } },
  ];
  assert.deepEqual(heatBounds(quiet), [null, null]);
  // At the floor exactly it counts.
  const busy = [
    { a: link.a, b: link.b, a_to_b: { sent: { bps: 5000, utilization: 0.5 } }, b_to_a: null },
  ];
  assert.deepEqual(heatBounds(busy), [0.5, 0.5]);
});

// --- formatting the panel prints --------------------------------------

check("fmtBits keeps the small-but-real and the large", () => {
  assert.equal(fmtBits(958400), "958 kb/s");
  assert.equal(fmtBits(1200000), "1.20 Mb/s");
  assert.equal(fmtBits(999), "999 b/s");
  assert.equal(fmtBits(12.5e9), "12.5 Gb/s");
  // A mutation campaign planted the decimal threshold at 11 instead of
  // 10 and every value above was pinned on one side of both: a value
  // in [10, 11) is the only one that tells the two thresholds apart.
  assert.equal(fmtBits(10.4e6), "10.4 Mb/s");
  assert.equal(fmtBits(null), "—");
});

check("fmtPct shows a number over 100%, not a clamp", () => {
  assert.equal(fmtPct(1.05), "105.0%");
  assert.equal(fmtPct(null), "—");
});

check("fmtPct never flattens a small real rate to zero", () => {
  // The lab's ping path: 850 kb/s on a 100 Gb/s port is 0.00083%.
  // Below 0.05% the number gets two significant figures (review
  // round 2, F6); zero stays zero.
  assert.equal(fmtPct(8.3e-6), "0.00083%");
  assert.equal(fmtPct(0.0004), "0.040%");
  assert.equal(fmtPct(0), "0.0%");
  assert.equal(fmtPct(0.0005), "0.1%");
});

// --- the sparkline math -----------------------------------------------

check("sparkSeries keeps only samples that have an out rate", () => {
  const samples = [
    { rates: null },
    { rates: { out_bps: 100 } },
    { rates: { in_bps: 50 } },
    { rates: { out_bps: 200 } },
  ];
  assert.deepEqual(sparkSeries(samples), [100, 200]);
  assert.deepEqual(sparkSeries([]), []);
});

check("sparkPath: two values over 100x34, max on top", () => {
  // v=100 with max=200 sits halfway: y = 3 + (1-0.5)*28 = 17
  assert.equal(sparkPath([100, 200], 100, 34), "0.0,17.0 100.0,3.0");
});

check("sparkPath: a flat series draws a flat line at the top", () => {
  assert.equal(sparkPath([5, 5, 5]), "0.0,3.0 118.0,3.0 236.0,3.0");
});

check("sparkPath: one value and no values draw nothing", () => {
  assert.equal(sparkPath([100]), "");
  assert.equal(sparkPath([]), "");
  assert.equal(sparkPath(null), "");
});

// --- fabric layout ---------------------------------------------------
// The traditional spine-leaf drawing: spines across the top, leaves
// below them, hosts at the bottom under the leaf they are attached to.
// The stage is 1200x800 in the checks below.

const fab = {
  devices: [
    "spine1", "spine2",
    "leaf1", "leaf2", "leaf3", "leaf4",
    "host1", "host2", "host3", "host4",
  ],
  attachments: [1, 2, 3, 4].map((i) => ({
    device: "host" + i,
    via: { device: "leaf" + i, name: "Ethernet8" },
  })),
  w: 1200,
  h: 800,
};

check("fabricLayout: rows are spines, leaves, hosts, top to bottom", () => {
  const p = fabricLayout(fab.devices, fab.attachments, fab.w, fab.h);
  assert.equal(p.spine1.y, fab.h * 0.24);
  assert.equal(p.spine2.y, fab.h * 0.24);
  assert.equal(p.leaf1.y, fab.h * 0.54);
  assert.equal(p.leaf4.y, fab.h * 0.54);
  assert.equal(p.host1.y, fab.h * 0.84);
  assert.ok(p.spine1.y < p.leaf1.y && p.leaf1.y < p.host1.y);
});

check("fabricLayout: each row spreads left to right by name", () => {
  const p = fabricLayout(fab.devices, fab.attachments, fab.w, fab.h);
  assert.ok(p.spine1.x < p.spine2.x);
  assert.ok(p.leaf1.x < p.leaf2.x && p.leaf2.x < p.leaf3.x && p.leaf3.x < p.leaf4.x);
});

check("fabricLayout: phone widths keep two hosts per leaf apart", () => {
  // Review round 1, F3: the two-host lab at phone widths read
  // "host32 host54" — the fan ran into the neighbour leaf's hosts
  // and half of them could not be tapped. The fan now stays inside
  // its leaf's slot, and drops to two sub-rows when even that
  // crowds the labels.
  const devs = ["spine1", "leaf1", "leaf2", "host1", "host2", "host3", "host4"];
  const att = [1, 2, 3, 4].map((i) => ({
    device: "host" + i,
    via: { device: i <= 2 ? "leaf1" : "leaf2", name: "Ethernet" + (8 + i) },
  }));
  for (const w of [280, 320, 360, 430]) {
    const p = fabricLayout(devs, att, w, 640);
    const hosts = ["host1", "host2", "host3", "host4"].map((h) => p[h]);
    for (let i = 0; i < hosts.length; i++)
      for (let j = i + 1; j < hosts.length; j++) {
        const a = hosts[i], b = hosts[j];
        const sep = Math.abs(a.x - b.x) >= 40 || Math.abs(a.y - b.y) >= 36;
        assert.ok(sep, `at ${w}px, host${i + 1} and host${j + 1} overlap: ${JSON.stringify(a)} vs ${JSON.stringify(b)}`);
      }
  }
});

check("fabricLayout: the desktop fan keeps its 56 px spacing", () => {
  const devs = ["leaf1", "leaf2", "host1", "host2", "host3", "host4"];
  const att = [1, 2, 3, 4].map((i) => ({
    device: "host" + i,
    via: { device: i <= 2 ? "leaf1" : "leaf2", name: "Ethernet" + (8 + i) },
  }));
  const p = fabricLayout(devs, att, 1200, 800);
  assert.ok(Math.abs(p.host2.x - p.host1.x - 56) < 0.01, `fan gap ${p.host2.x - p.host1.x}`);
  assert.equal(p.host1.y, p.host2.y);
});

check("fabricLayout: an ultrawide stage caps and centers the drawing", () => {
  // Review round 2, F10: past 1400 px of usable width the rows stop
  // spreading — the map stays a chosen picture, centered, instead of
  // thin low-contrast lines across 3440 px.
  const p = fabricLayout(fab.devices, fab.attachments, 3440, 900);
  const span = p.leaf4.x - p.leaf1.x;
  assert.ok(span <= 1400, `leaf span ${span} exceeds the cap`);
  const mid = (p.leaf1.x + p.leaf4.x) / 2;
  assert.ok(Math.abs(mid - 1720) < 1, `drawing center ${mid} is not the stage center`);
  // Under the cap nothing changes: the fixture's 1200 px stage keeps
  // its even, symmetric spread inside the padding.
  const q = fabricLayout(fab.devices, fab.attachments, fab.w, fab.h);
  const pad = Math.max(64, fab.w * 0.055);
  assert.ok(
    Math.abs((q.leaf1.x - pad) - (fab.w - pad - q.leaf4.x)) < 0.01,
    "under the cap the row spread stays symmetric in the padding");
});

check("fabricLayout: a host sits directly below its leaf", () => {
  const p = fabricLayout(fab.devices, fab.attachments, fab.w, fab.h);
  for (const i of [1, 2, 3, 4]) {
    assert.equal(p["host" + i].x, p["leaf" + i].x);
    assert.equal(p["host" + i].y, fab.h * 0.84);
  }
});

check("fabricLayout: two hosts on one leaf fan out around it", () => {
  const p = fabricLayout(
    ["spine1", "leaf1", "ha", "hb"],
    [
      { device: "ha", via: { device: "leaf1", name: "Ethernet8" } },
      { device: "hb", via: { device: "leaf1", name: "Ethernet12" } },
    ],
    fab.w, fab.h);
  assert.equal(p.ha.x, p.leaf1.x - 28);
  assert.equal(p.hb.x, p.leaf1.x + 28);
  assert.equal(p.ha.y, p.hb.y);
});

check("fabricLayout: an unknown name falls in the middle row", () => {
  const p = fabricLayout(["core1", "spine1", "leaf1"], [], fab.w, fab.h);
  assert.equal(p.core1.y, fab.h * 0.54);
  assert.notEqual(p.core1.y, p.spine1.y);
});

check("fabricLayout: every device lands inside the stage", () => {
  const p = fabricLayout(fab.devices, fab.attachments, fab.w, fab.h);
  const padX = Math.max(64, fab.w * 0.055);
  for (const d of fab.devices) {
    assert.ok(p[d].x >= padX && p[d].x <= fab.w - padX, d + " x");
    assert.ok(p[d].y > 0 && p[d].y < fab.h, d + " y");
  }
});

// --- the page's state and display ---------------------------------
// The sequence rule, the event normalization and the per-edge display
// are pulled out of app.js into util.js, so the property check runs
// the same code the screen does. These are the planted cases for
// that code: one event shape per rule, one boundary per ramp, and
// the ghost that must carry no numbers.

const A = { device: "leaf1", name: "Ethernet0" };
const Bd = { device: "spine1", name: "Ethernet0" };
const pageKey = linkKey({ a: A, b: Bd });
const dir = (bps, util) => (bps == null ? null : { sent: { bps, utilization: util } });
const lnk = (abBps, abU, baBps, baU) => ({ a: A, b: Bd, a_to_b: dir(abBps, abU), b_to_a: dir(baBps, baU) });

check("eventSeq: an older seq is refused and the page keeps its pass", () => {
  assert.deepEqual(eventSeq(5, 4), { apply: false, seq: 5 });
  assert.deepEqual(eventSeq(5, -1), { apply: false, seq: 5 });
});

check("eventSeq: same-seq and newer events are applied", () => {
  // Within a pass the rates event is newer data, not a stale one.
  assert.deepEqual(eventSeq(5, 5), { apply: true, seq: 5 });
  assert.deepEqual(eventSeq(5, 6), { apply: true, seq: 6 });
});

check("eventSeq: a missing seq on either side never refuses", () => {
  assert.deepEqual(eventSeq(-1, 3), { apply: true, seq: 3 }); // first paint predates seq
  assert.deepEqual(eventSeq(5, null), { apply: true, seq: 5 }); // the page's seq stays
});

check("applyBody: the topology shape carries links and diff", () => {
  const l = lnk(null, null, null, null);
  const r = applyBody(-1, { seq: 2, links: { seq: 2, links: [l], polled_at: "t" }, diff: { discrepancies: [] } }, null);
  assert.equal(r.applied, true);
  assert.equal(r.seq, 2);
  assert.deepEqual(r.body.links, [l]);
  assert.deepEqual(r.body.diff, { discrepancies: [] });
});

check("applyBody: a rates event keeps the diff the page already has", () => {
  const d = { discrepancies: [{ kind: "down" }] };
  const r = applyBody(1, { seq: 2, links: [lnk(null, null, null, null)] }, d);
  assert.equal(r.applied, true);
  assert.deepEqual(r.body.diff, d);
});

check("applyBody: an older, malformed or absent event is refused", () => {
  assert.equal(applyBody(3, { seq: 2, links: [lnk(null, null, null, null)] }, null).applied, false);
  assert.equal(applyBody(-1, { seq: 1, links: "x" }, null).applied, false);
  assert.equal(applyBody(-1, null, null).applied, false);
});

check("edgeDisplay: absolute reads the ramp, the label is the hotter direction's rate", () => {
  const d = edgeDisplay("absolute", [lnk(5e9, 0.05, 2e9, 0.02)], { discrepancies: [] }, pageKey);
  assert.equal(d.cls, "h1"); // 0.05 is low, not quiet: the step's upTo is exclusive
  assert.equal(d.labelBps, 5e9);
});

check("edgeDisplay: absolute with no sent data is no data, never quiet", () => {
  const d = edgeDisplay("absolute", [lnk(null, null, null, null)], { discrepancies: [] }, pageKey);
  assert.equal(d.cls, null);
  assert.equal(d.labelBps, null);
});

check("edgeDisplay: relative reads a lone moving Link busiest", () => {
  const d = edgeDisplay("relative", [lnk(9e5, 9e-6, null, null)], { discrepancies: [] }, pageKey);
  assert.equal(d.cls, "h4");
  assert.equal(d.labelBps, 9e5);
});

check("edgeDisplay: measured and quiet reads the not-moving color; no counters read no data", () => {
  const d = edgeDisplay("relative", [lnk(500, 5e-9, null, null)], { discrepancies: [] }, pageKey);
  assert.equal(d.cls, "h0", "a measured Link under the moving floor is quiet, not no-data");
  assert.equal(d.labelBps, 500);
  const n = edgeDisplay("relative", [lnk(null, null, null, null)], { discrepancies: [] }, pageKey);
  assert.equal(n.cls, null);
  assert.equal(n.labelBps, null);
});

check("edgeDisplay: a ghost carries no rate and the red word", () => {
  const diff = { discrepancies: [{ kind: "down", intended: { a: A, b: Bd } }] };
  const d = edgeDisplay("relative", [], diff, pageKey);
  assert.equal(d.ghost, true);
  assert.equal(d.cls, null);
  assert.equal(d.labelBps, null);
});

check("edgeDisplay: a discovered Link a stale diff names is wrong, not a ghost", () => {
  const l = lnk(null, null, null, null);
  const down = { discrepancies: [{ kind: "down", intended: { a: A, b: Bd } }] };
  // A discovered unit wins, exactly as renderStructure draws a ghost
  // only for a key that is not discovered.
  const d0 = edgeDisplay("absolute", [l], down, pageKey);
  assert.equal(d0.ghost, false);
  assert.equal(d0.wrong, true);
  const inc = { inconsistencies: [{ local: A, remote: Bd }] };
  const d = edgeDisplay("absolute", [l], inc, pageKey);
  assert.equal(d.ghost, false);
  assert.equal(d.oneSided, true);
  assert.equal(d.wrong, false);
});

check("edgeDisplay: a miswired discovered Link is wrong", () => {
  const wrongEnd = { device: "leaf1", name: "Ethernet8" };
  const l = { a: wrongEnd, b: Bd, a_to_b: null, b_to_a: null };
  const mis = { discrepancies: [{ kind: "miswired", intended: { a: A, b: Bd }, discovered: { a: wrongEnd, b: Bd } }] };
  const d = edgeDisplay("absolute", [l], mis, linkKey(l));
  assert.equal(d.ghost, false);
  assert.equal(d.wrong, true);
});

check("unitId: a bundle keys by device pair, a Link by its Interfaces", () => {
  assert.equal(unitId({ members: [1], key: "leaf1<->spine1" }), "leaf1<->spine1");
  assert.equal(unitId(lnk(null, null, null, null)), pageKey);
});

// ---- Virtual Networks (M4) -----------------------------------------

check("stepLine: every kind renders the way the controller's preview does", () => {
  const port = { device: "leaf1", name: "Ethernet8" };
  assert.equal(stepLine({ kind: "remove-address", device: "leaf1", prefix: "10.1.1.1/24", port }),
    "leaf1: remove address 10.1.1.1/24 from leaf1:Ethernet8");
  assert.equal(stepLine({ kind: "create-vlan", device: "leaf1", vlan_id: 100 }),
    "leaf1: create VLAN 100");
  assert.equal(stepLine({ kind: "add-member", device: "leaf1", vlan_id: 100, port }),
    "leaf1: add leaf1:Ethernet8 untagged to VLAN 100");
  assert.equal(stepLine({ kind: "add-gateway", device: "leaf1", vlan_id: 100, prefix: "10.1.100.1/24" }),
    "leaf1: give Vlan100 the gateway 10.1.100.1/24");
  assert.equal(stepLine({ kind: "remove-gateway", device: "leaf1", vlan_id: 100, prefix: "10.1.100.1/24" }),
    "leaf1: remove gateway 10.1.100.1/24 from Vlan100");
  assert.equal(stepLine({ kind: "remove-member", device: "leaf1", vlan_id: 100, port }),
    "leaf1: remove leaf1:Ethernet8 from VLAN 100");
  assert.equal(stepLine({ kind: "delete-vlan", device: "leaf1", vlan_id: 100 }),
    "leaf1: delete VLAN 100");
  assert.equal(stepLine({ kind: "restore-address", device: "leaf1", prefix: "10.1.1.1/24", port }),
    "leaf1: put address 10.1.1.1/24 back on leaf1:Ethernet8");
});

check("vnetStatusClass: each status has its class", () => {
  assert.equal(vnetStatusClass("pending"), "st-pending");
  assert.equal(vnetStatusClass("applied"), "st-applied");
  assert.equal(vnetStatusClass("partially-applied"), "st-partial");
  assert.equal(vnetStatusClass("drifted"), "st-drifted");
  assert.equal(vnetStatusClass("failed"), "st-failed");
  assert.equal(vnetStatusClass(undefined), "st-pending");
});

check("memberDevice: one Device or none", () => {
  assert.equal(memberDevice([]), null);
  assert.equal(memberDevice(null), null);
  assert.equal(memberDevice([{ device: "leaf1", name: "Ethernet8" }]), "leaf1");
  assert.equal(memberDevice([
    { device: "leaf1", name: "Ethernet8" },
    { device: "leaf1", name: "Ethernet12" },
  ]), "leaf1");
  assert.equal(memberDevice([
    { device: "leaf1", name: "Ethernet8" },
    { device: "leaf2", name: "Ethernet8" },
  ]), null);
});

// ---- Attachment wires carry heat (M4, #53) --------------------------

check("attachmentHeat: the busier direction, and no speed means no utilization", () => {
  const h = attachmentHeat({ in_bps: 1000, out_bps: 9000, speed_bps: 100000 });
  assert.equal(h.valueBps, 9000);
  assert.equal(h.value, 9000 / 100000);
  assert.equal(h.cls, heatClass(9000 / 100000));
  // Host speeds stay optional: a bit rate without a speed is a rate,
  // never a share of nothing.
  const noSpeed = attachmentHeat({ in_bps: 5000, out_bps: 0, speed_bps: 0 });
  assert.equal(noSpeed.valueBps, 5000);
  assert.equal(noSpeed.value, null);
  assert.equal(noSpeed.cls, null);
  const oneSided = attachmentHeat({ in_bps: null, out_bps: 2000, speed_bps: 40000 });
  assert.equal(oneSided.valueBps, 2000);
  assert.equal(oneSided.value, 2000 / 40000);
  const none = attachmentHeat(null);
  assert.deepEqual(none, { value: null, valueBps: null, cls: null });
});

check("attachmentDisplay: the same ranks and words as a fabric Link", () => {
  // Absolute: the ramp over the utilization.
  const abs = { in_bps: 0, out_bps: 30000, speed_bps: 100000 }; // 0.3 -> h2
  assert.equal(attachmentDisplay(abs, "absolute", null, null).cls, "h2");
  // Relative: a measured quiet wire reads the not-moving color.
  const quiet = { in_bps: 0, out_bps: 0, speed_bps: 100000 };
  assert.equal(attachmentDisplay(quiet, "relative", 0.01, 0.1).cls, "h0");
  // Below the moving floor the wire is not ranked: still h0, not hot.
  const bg = { in_bps: 0, out_bps: 100, speed_bps: 100000 };
  assert.equal(attachmentDisplay(bg, "relative", 0.01, 0.1).cls, "h0");
  // A moving wire ranks in the folded set: at the top, hottest.
  const top = { in_bps: 0, out_bps: 50000, speed_bps: 100000 };
  assert.equal(attachmentDisplay(top, "relative", 0.01, 0.1).cls, "h4");
  // No rates at all is no data, never quiet.
  assert.equal(attachmentDisplay(null, "relative", 0.01, 0.1).cls, null);
  assert.equal(attachmentDisplay(null, "absolute", null, null).cls, null);
});

check("foldBounds: one moving set ranks wires and Links together", () => {
  assert.deepEqual(foldBounds([0.02, 0.05], [0.001, 0.5]), [0.001, 0.5]);
  assert.deepEqual(foldBounds([null, null], [null, 0]), [null, null]);
  assert.deepEqual(foldBounds([0.02, 0.05], []), [0.02, 0.05]);
  assert.deepEqual(foldBounds(null, [0.3]), [0.3, 0.3]);
});

check("edgeDisplay: a folded wire moves the fabric's rank", () => {
  // Two moving Links on different device pairs (a linkKey is the two
  // ends, so two Links between the same pair are the same key), 2%
  // and 1% of their ports, both above the moving floor.
  const l1 = lnk(20000, 0.02, null, null);
  const l2 = { a: { device: "leaf2", name: "Ethernet0" }, b: { device: "spine2", name: "Ethernet4" }, a_to_b: dir(10000, 0.01), b_to_a: null };
  const key2 = linkKey(l2);
  // Alone in the moving set, the quieter Link is the quietest mover:
  // h0 raised to h1 by the moving rank.
  assert.equal(edgeDisplay("relative", [l1, l2], null, key2).cls, "h1");
  // With a wire at 0.1% folded in, the set has spread and the Link
  // reads its rank in it: log10(0.01/0.001)/log10(0.02/0.001) ~ 0.77.
  assert.equal(edgeDisplay("relative", [l1, l2], null, key2, [0.001]).cls, "h3");
});

console.log("\n" + n + " checks passed");

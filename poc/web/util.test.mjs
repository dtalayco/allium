// The planted case for the heat map's shared computation: known
// rate/speed pairs (and a no-speed case) fed to the same functions
// the page renders with, checked for the exact percentage, direction
// handling and color class. Run with `node web/util.test.mjs`, or
// `make web-test`. It exits non-zero on the first mismatch and
// prints each check it passes.
import assert from "node:assert/strict";

import {
  heatClass, heatLabel, sentUtilization, linkHeat, linkKey, linkState,
  relativeClass, heatBounds, fmtBits, fmtPct, sparkSeries, sparkPath,
  ghostLinks, fabricLayout,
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
  assert.equal(fmtPct(u), "0.0%");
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

check("relative: quietest h0, busiest h4, mid of a 100x range h2", () => {
  assert.equal(relativeClass(1e-6, 1e-6, 1e-4), "h0");
  assert.equal(relativeClass(1e-4, 1e-6, 1e-4), "h4");
  assert.equal(relativeClass(1e-5, 1e-6, 1e-4), "h2");
});

check("relative: one moving Link reads high, not hot", () => {
  // t is pinned at 0.6, just over the h2/h3 boundary: the only Link
  // moving stands out (orange) without claiming 90%+ of port speed.
  assert.equal(relativeClass(1e-4, 1e-4, 1e-4), "h3");
});

check("relative: equally busy Links (span under 2x) all read high, not hot", () => {
  // The lab runs two equal uplinks: the log span is near zero, and
  // without the pin the class is floating-point noise that flips on
  // every event. Span under 2x pins every moving Link at the same
  // mid heat; a real 2x difference still ranks.
  const min = 9.6e-5, mid = 1.0e-4, max = 1.005e-4; // ~1% spread
  assert.equal(relativeClass(min, min, max), "h3");
  assert.equal(relativeClass(mid, min, max), "h3");
  assert.equal(relativeClass(max, min, max), "h3");
  assert.equal(relativeClass(2e-4, 1e-4, 2e-4), "h4"); // 2x ranks
  assert.equal(relativeClass(1e-4, 1e-4, 2e-4), "h0");
});

check("relative: nulls and zeros give no class", () => {
  assert.equal(relativeClass(null, 1e-6, 1e-4), null);
  assert.equal(relativeClass(1e-5, null, 1e-4), null);
  assert.equal(relativeClass(0, 1e-6, 1e-4), null);
});

check("heatBounds over a body: min and max of moving sent utilizations", () => {
  const body = [
    link, // a_to_b 958400 bps, b_to_a 1200 bps: both move
    { a: link.b, b: link.a, a_to_b: { sent: { bps: 1000000, utilization: 1e-4 } }, b_to_a: null },
    { a: link.a, b: link.b, a_to_b: null, b_to_a: { sent: { utilization: null } } },
  ];
  assert.deepEqual(heatBounds(body), [1.2e-8, 1e-4]);
  assert.deepEqual(heatBounds([]), [null, null]);
});

check("heatBounds: below the floor a Link is not moving", () => {
  // Background-level traffic, under the 1 kb/s floor: no bounds, so the
  // relative scale has nothing to rank and the fabric reads quiet.
  const quiet = [
    { a: link.a, b: link.b, a_to_b: { sent: { bps: 500, utilization: 0.5 } }, b_to_a: { sent: { bps: 120, utilization: 0.2 } } },
  ];
  assert.deepEqual(heatBounds(quiet), [null, null]);
  // At the floor exactly it counts.
  const busy = [
    { a: link.a, b: link.b, a_to_b: { sent: { bps: 1000, utilization: 0.5 } }, b_to_a: null },
  ];
  assert.deepEqual(heatBounds(busy), [0.5, 0.5]);
});

// --- formatting the panel prints --------------------------------------

check("fmtBits keeps the small-but-real and the large", () => {
  assert.equal(fmtBits(958400), "958 kb/s");
  assert.equal(fmtBits(1200000), "1.20 Mb/s");
  assert.equal(fmtBits(999), "999 b/s");
  assert.equal(fmtBits(12.5e9), "12.5 Gb/s");
  assert.equal(fmtBits(null), "—");
});

check("fmtPct shows a number over 100%, not a clamp", () => {
  assert.equal(fmtPct(1.05), "105.0%");
  assert.equal(fmtPct(null), "—");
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

console.log("\n" + n + " checks passed");

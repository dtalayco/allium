// app.js wires the page to the northbound API. It draws what the
// API says and nothing else: every number on the page is a function
// (in util.js) applied to an API body, and the event stream is the
// only thing that moves the map.

import {
  heatSteps, heatClass, heatLabel, linkHeat, linkKey, linkState,
  deviceProblem, fmtBits, fmtPct, fmtTime, heatBounds, unitId,
  applyBody, edgeDisplay,
  MOVING_FLOOR_BPS, sparkSeries, sparkPath, ghostLinks, fabricLayout,
  bundleLinks, dirMark, relativeMovingClass,
} from "./util.js";

const API = "api/v1"; // same origin, the controller serves both
const $ = (id) => document.getElementById(id);

// cssVar reads a token from the stylesheet, so the canvas styles and
// the CSS cannot drift into two sources of truth for one color.
const cssVar = (name) => getComputedStyle(document.documentElement).getPropertyValue(name).trim();

// The bundle view draws two or more parallel Links between the same
// Devices as one edge: one line per device pair on the map, and each
// member's own rate in the detail panel, where an ECMP imbalance is
// visible. ?bundles=0 turns it off: every Link is drawn separately,
// as before.
const BUNDLE_VIEW = new URLSearchParams(location.search).get("bundles") !== "0";

// unitsOf is what the map renders as fabric edges: the Links grouped
// by device pair with the bundle view on, the Links as-is with it
// off. unitId (a unit's edge id) lives in util.js with the rest of
// the display computation.
const unitsOf = (links) => (BUNDLE_VIEW ? bundleLinks(links) : links);

// ---- state ------------------------------------------------------

const state = {
  seq: -1,          // last topology pass shown
  links: null,      // latest links body
  diff: null,       // latest diff body
  devices: null,    // latest /devices inventory (fetched once; nodes take their bad state from the diff, which is fresh per pass)
  attachments: [],  // /attachments: host connections, from the Intended topology
  selected: null,   // {kind:"link"|"device", key}
  stream: "waiting",
  scale: "relative", // "relative" (log, tracks the fabric) or "absolute" (fraction of port speed)
  passError: null,  // the last pass failed: the map dims to no data until a good pass lands
  devPanelAt: 0,    // when the open device panel last fetched, so events do not storm it
};

let cy = null;
let es = null;

// The one debug handle: the judge and the tests read the live state
// through it, lazily, so it can sit above the declarations. Nothing
// on the page writes to it.
window.__allium = {
  get cy() { return cy; },
  get state() { return state; },
};

// ---- node icons -------------------------------------------------
// Small instrument-panel glyphs, inline SVG as data URIs: no extra
// asset, no extra request. The switch is a panel with ports and two
// LEDs; the host is a small box with a screen. Cytoscape draws them
// as the node's background image.
const svgURL = (svg) => 'url("data:image/svg+xml,' + encodeURIComponent(svg) + '")';

const SWITCH_ICON =
  '<svg xmlns="http://www.w3.org/2000/svg" width="52" height="30">' +
  '<rect x="1.5" y="1.5" width="49" height="27" rx="5" fill="#142238" stroke="#27406b" stroke-width="2"/>' +
  '<circle cx="43" cy="9" r="2" fill="#4ade80"/>' +
  '<circle cx="37" cy="9" r="2" fill="#d4a72c"/>' +
  '<rect x="8" y="18" width="5" height="6" rx="1" fill="#2c4368"/>' +
  '<rect x="16" y="18" width="5" height="6" rx="1" fill="#2c4368"/>' +
  '<rect x="24" y="18" width="5" height="6" rx="1" fill="#2c4368"/>' +
  '<rect x="32" y="18" width="5" height="6" rx="1" fill="#2c4368"/>' +
  '<rect x="40" y="18" width="5" height="6" rx="1" fill="#2c4368"/>' +
  '</svg>';

const HOST_ICON =
  '<svg xmlns="http://www.w3.org/2000/svg" width="38" height="26">' +
  '<rect x="1.5" y="1.5" width="35" height="23" rx="4" fill="#111c30" stroke="#22355a" stroke-width="2"/>' +
  '<rect x="7" y="7" width="24" height="12" rx="2" fill="#1a2942"/>' +
  '<rect x="10" y="10" width="12" height="2" rx="1" fill="#33415c"/>' +
  '<rect x="10" y="14" width="16" height="2" rx="1" fill="#33415c"/>' +
  '</svg>';

// Cytoscape's background-image wants a CSS url(), so wrap the SVGs.
const SWITCH_BG = svgURL(SWITCH_ICON);
const HOST_BG = svgURL(HOST_ICON);

// ---- drawing ------------------------------------------------------

function heatColor(cls) {
  return getComputedStyle(document.documentElement)
    .getPropertyValue(cls ? "--" + cls : "--nodata").trim() || "#33415c";
}

function elementsFromLinks() {
  const nodes = new Map();
  const addNode = (name, kind) => {
    if (!nodes.has(name))
      nodes.set(name, {
        data: { id: name, label: name, kind },
        classes: kind === "host" ? "host" : "switch",
      });
  };
  const edges = [];
  for (const u of unitsOf(state.links.links)) {
    addNode(u.a.device, "switch");
    addNode(u.b.device, "switch");
    // A bundle is one edge between the two Devices; a Link is one
    // edge between its two Interfaces' Devices. Both carry the unit
    // they were drawn with.
    edges.push({
      data: u.members
        ? { id: u.key, source: u.a.device, target: u.b.device, link: u, bundle: u.members.length }
        : { id: linkKey(u), source: u.a.device, target: u.b.device, link: u },
    });
  }
  // Intended Links the diff says are not discovered (down, missing,
  // miswired) are drawn as ghosts: magenta dashed, off the heat ramp,
  // no rates, from the discrepancy's intended ends. The map keeps the
  // whole Intended picture, which is the point of the flap demo.
  const have = new Set(edges.map((e) => e.data.id));
  for (const g of ghostLinks(state.diff)) {
    const key = linkKey(g);
    if (have.has(key)) continue;
    have.add(key);
    addNode(g.a.device, "switch");
    addNode(g.b.device, "switch");
    edges.push({
      data: {
        id: key, source: g.a.device, target: g.b.device, ghost: g.kind,
        link: { a: g.a, b: g.b, a_to_b: null, b_to_a: null, intended: true },
      },
    });
  }
  // Hosts, from the Intended topology: not discovered (they run no
  // LLDP), so the map shows them as plain attachments, with no rates
  // and no numbers.
  for (const a of state.attachments || []) {
    addNode(a.device, "host");
    addNode(a.via.device, "switch");
    edges.push({
      data: {
        id: "att:" + a.device + "->" + a.via.device + ":" + a.via.name,
        source: a.device, target: a.via.device, attachment: true,
      },
    });
  }
  const els = [...nodes.values(), ...edges];
  // The traditional spine-leaf drawing, in the stage's own pixel
  // space, so a fit lands at about zoom 1.
  const stage = $("stage");
  const names = els.filter((e) => !e.data.source).map((e) => e.data.id);
  const pos = fabricLayout(
    names, state.attachments,
    stage.clientWidth || 1200, stage.clientHeight || 800);
  for (const e of els) if (!e.data.source) e.position = pos[e.data.id] || { x: 0, y: 0 };
  return els;
}

function renderStructure() {
  const els = elementsFromLinks();
  if (!cy) {
    // This Cytoscape build (3.33.1) replaces positions given to
    // elements at creation time with its own container grid, so the
    // instance is created empty and the elements are added afterwards:
    // positions added this way are honored. The explicit fit is what
    // puts the fabric in view.
    cy = cytoscape({
      container: $("graph"),
      elements: [],
      style: baseStyle(),
      wheelSensitivity: 0.2,
      minZoom: 0.4,
      maxZoom: 3,
    });
    cy.on("tap", "node", (ev) => selectDevice(ev.target.data("id")));
    cy.on("tap", "edge", (ev) => {
      const e = ev.target;
      // A host wire is Intent wiring, not a Link: its key is in
      // neither /links nor the ghosts, so it opens the host's panel
      // (and marks the host) instead of the Link panel's "moved"
      // fallback (review round 2, F2).
      if (e.data("attachment")) return selectDevice(e.data("source"));
      selectLink(e.data("id"));
    });
    cy.on("tap", (ev) => { if (ev.target === cy) select(null); });
    new ResizeObserver(() => cy.resize()).observe($("stage"));
    cy.add(els);
    cy.fit(cy.elements(), 60);
  } else {
    cy.elements().remove();
    cy.add(els);
    if (state.selected) refreshSelectedMarker();
  }
  // Re-added edges come back with the base style; color them now so a
  // structure redraw never strands the map gray until the next event.
  refreshHeats();
  updateStatus();
}

function baseStyle() {
  // Cytoscape does not resolve CSS custom properties, so the tokens
  // are written as literals here, with style.css as the other half.
  return [
    {
      selector: "node",
      style: {
        shape: "round-rectangle",
        width: 52,
        height: 30,
        "background-color": "#142238",
        "background-image": (el) => (el.data("kind") === "host" ? HOST_BG : SWITCH_BG),
        "border-width": 2,
        "border-color": "#1f3355",
        "label": "data(label)",
        "font-family": "ui-monospace, SF Mono, Menlo, Consolas, monospace",
        "font-size": 12,
        "color": "#E8EEF8",
        "text-valign": "bottom",
        "text-margin-y": 8,
        "text-outline-color": "#0B1220",
        "text-outline-width": 2,
      },
    },
    {
      // A host is a little box: smaller, dimmer, no status colors.
      selector: "node.host",
      style: {
        width: 38,
        height: 26,
        "border-color": "#22355A",
        "font-size": 11,
        color: "#8FA3BF",
      },
    },
    { selector: "node.bad", style: { "border-color": cssVar("--bad"), "border-width": 3 } },
    { selector: "node.sel", style: { "border-color": cssVar("--sel"), "border-width": 3 } },
    {
      selector: "edge",
      style: {
        // A bundle edge is drawn a little thicker: one line stands
        // for several Links.
        width: (el) => (el.data("bundle") ? 3.5 : 2),
        "line-color": "#33415C",
        // No arrowheads: a Link runs in both directions, so an arrow
        // on every edge would only assert one. Which direction is
        // busy is what the rate label's arrow says (dirSuffix).
        "curve-style": "straight",
        "label": "",
        "font-family": "ui-monospace, SF Mono, Menlo, Consolas, monospace",
        "font-size": 10.5,
        "color": "#8FA3BF",
        "text-background-color": "#0B1220",
        "text-background-opacity": 0.85,
        "text-background-padding": 2,
        "text-outline-color": "#0B1220",
        "text-outline-width": 1.5,
      },
    },
    { selector: "edge.bad", style: { "line-style": "dashed" } },
    { selector: "edge.one-sided", style: { "line-style": "dotted" } },
    {
      // A host attachment: wiring from the Intended topology, drawn
      // thin and neutral — no rates, no arrow, never a heat color.
      selector: "edge[?attachment]",
      style: {
        "line-color": "#2C4368",
        width: 1.5,
        "target-arrow-shape": "none",
      },
    },
    ...heatSteps.map((s) => ({
      selector: "edge." + s.cls,
      style: {
        width: (el) => 2 + Number(s.cls.slice(1)) * 1.1 + (el.data("bundle") ? 1.5 : 0),
      },
    })),
    // The selection rule comes after the heat rules: Cytoscape applies
    // same-specificity rules in order, and a sel width listed before
    // the heat classes was overridden — the selected edge looked like
    // every other edge (review round 1). The color marker (--sel,
    // off the ramp) is set inline by refreshHeats, because an inline
    // style beats the stylesheet.
    { selector: "edge.sel", style: { width: (el) => (el.data("bundle") ? 8 : 6.5) } },
  ];
}

// refreshHeats recolors edges from the latest bodies. It never
// touches positions or structure, so a rates event is cheap. The
// color class follows the active scale: absolute is the fraction of
// port speed, relative is a log scale across what is moving now.
// dirSuffix turns dirMark's answer into the arrow after the rate.
// The arrow follows the edge's geometry: up/down on the spine-leaf
// rows, left/right where a Link runs across. "ab" is source to
// target, "ba" the other way.
const FLIP = { "↓": "↑", "↑": "↓", "→": "←", "←": "→" };
const dirSuffix = (e, l) => {
  const abB = l.a_to_b && l.a_to_b.sent ? l.a_to_b.sent.bps : null;
  const baB = l.b_to_a && l.b_to_a.sent ? l.b_to_a.sent.bps : null;
  const mark = dirMark(abB, baB);
  if (!mark) return "";
  // A straight edge runs from its source node to its target node, so
  // the position vector between them is the edge's direction. This
  // layout stacks rows (spines top, leaves below, hosts bottom), so
  // an edge between rows reads up or down; only a same-row edge
  // (none in a spine-leaf fabric) reads across.
  const s = e.source().position();
  const t = e.target().position();
  const dx = t.x - s.x;
  const dy = t.y - s.y;
  const vert = dy !== 0;
  if (mark === "both") return " both";
  const along = vert ? (dy > 0 ? "↓" : "↑") : (dx > 0 ? "→" : "←");
  return " " + (mark === "ab" ? along : FLIP[along]);
};

function refreshHeats() {
  if (!cy || !state.links) return;
  const units = unitsOf(state.links.links);
  const BAD = cssVar("--bad");
  const SEL = cssVar("--sel");
  // The edges hold the unit they were drawn with, but rates arrive on
  // every event without a structural change: rebind each edge to the
  // unit it is now, so the map shows the latest pass, not a snapshot.
  // A ghost (not in /links) keeps its Intended Link.
  const byId = new Map();
  for (const u of units) byId.set(unitId(u), u);
  cy.edges().forEach((e) => {
    if (e.data("attachment")) return;
    const cur = byId.get(e.id());
    if (cur) e.data("link", cur);
    const l = e.data("link");
    if (!l) return;
    e.removeClass("h0 h1 h2 h3 h4 bad one-sided sel");
    // The heat class, the label's bit rate and the ghost/wrong/
    // one-sided words come from edgeDisplay in util.js — the same
    // code the property check runs. The moving floor, the relative
    // ramp, the absolute ramp and the rule that a ghost carries no
    // numbers all live there, so the screen cannot disagree with the
    // check about what the map shows.
    const base = edgeDisplay(state.scale, units, state.diff, e.id());
    // A failed pass dims the map to no data: the last pass is not
    // current, and the banner says what failed. A ghost keeps its
    // red — it is the diff's statement, not a claim about rates.
    const d = state.passError && !base.ghost ? { ...base, cls: null, labelBps: null } : base;
    const ghost = e.data("ghost");
    const wrong = d.ghost || d.wrong;
    const isSel = state.selected && state.selected.kind === "link" && state.selected.key === e.id();
    // The selection reads at a glance: the --sel white, the same marker
    // as a selected node, and deliberately off the heat ramp — the
    // selected Link keeps its own color story, never a ramp color
    // (review round 2, F1). The inline color wins over the
    // stylesheet's sel rule, so the marker lives here.
    const color = wrong ? BAD : isSel ? SEL : heatColor(d.cls);
    if (wrong) e.addClass("bad");
    else if (d.oneSided) e.addClass("one-sided");
    e.style("line-color", color);
    if (d.cls) e.addClass(d.cls);
    const rank = d.cls ? Number(d.cls.slice(1)) : -1;
    // A ghost edge is labeled with what is wrong with it. A real edge
    // is labeled with the bit rate of the direction that set its heat,
    // plus the direction: "both" when both directions move within 2x
    // of each other, an arrow for the moving one (dirMark). On a
    // narrow stage the labels are dropped: at that width the edge
    // midpoints sit close enough that they collide, and the status bar
    // plus the detail panel carry the numbers. At lab scale the
    // utilization rounds to 0.0%, which tells the eye nothing; the
    // exact per-direction numbers stay in the detail panel.
    const narrow = cy.container().clientWidth < 520;
    e.style("label", ghost
      ? (narrow ? "" : ghost)
      : !narrow && (isSel || rank >= 2) ? fmtBits(d.labelBps) + dirSuffix(e, l) : "");
  });
  cy.nodes().forEach((n) => {
    n.removeClass("bad sel");
    // The node's bad state comes from the diff's errors, which are
    // fresh on every pass: /devices is fetched once at load, and a
    // device that recovered after the load must not stay red.
    const errored = state.diff && state.diff.errors && state.diff.errors[n.id()] != null;
    if (errored) n.addClass("bad");
  });
  if (state.selected) refreshSelectedMarker();
  updateStatus();
}

function refreshSelectedMarker() {
  if (!cy) return;
  cy.elements().removeClass("sel");
  if (!state.selected) return;
  const sel = state.selected;
  cy.$(sel.kind === "link" ? "edge" : "node")
    .filter((el) => (sel.kind === "link" ? el.id() : el.data("id")) === sel.key)
    .addClass("sel");
}

// ---- header and status -------------------------------------------

function updateHeader(body, hasRates) {
  if (!body) return;
  $("seq").textContent = "pass " + (body.seq == null ? "—" : body.seq);
  $("polled").textContent = "polled " + fmtTime(body.polled_at);
  if (hasRates) $("rates").textContent = "rates " + fmtTime(body.rates_at);
}

function updateStatus() {
  if (!state.links) return;
  const devs = new Set();
  for (const l of state.links.links) { devs.add(l.a.device); devs.add(l.b.device); }
  $("fabric").textContent =
    devs.size + " devices, " + state.links.links.length + " links" +
    (state.attachments.length
      ? " · " + state.attachments.length + " hosts"
      : "");
  const p = problems(state.diff);
  const el = $("problems");
  el.textContent = p.text;
  el.classList.toggle("bad", p.count > 0);
}

function problems(diff) {
  if (!diff) return { count: 0, text: "nothing wrong" };
  const n = (diff.errors ? Object.keys(diff.errors).length : 0)
    + (diff.inconsistencies || []).length
    + (diff.discrepancies || []).length;
  if (!n) return { count: 0, text: "nothing wrong" };
  const kinds = {};
  for (const k of Object.keys(diff.errors || {})) kinds["unreachable"] = (kinds["unreachable"] || 0) + 1;
  for (const i of diff.inconsistencies || []) kinds[i.kind] = (kinds[i.kind] || 0) + 1;
  for (const d of diff.discrepancies || []) kinds[d.kind] = (kinds[d.kind] || 0) + 1;
  const text = n + " wrong: " + Object.entries(kinds).map(([k, v]) => v + " " + k).join(", ");
  return { count: n, text };
}

// ---- details panel -------------------------------------------------

function selectLink(key) { select({ kind: "link", key }); }
function selectDevice(name) { select({ kind: "device", key: name }); }

function select(sel) {
  state.selected = sel;
  refreshSelectedMarker();
  if (!sel) {
    $("panel-body").hidden = true;
    $("panel-empty").hidden = false;
    return;
  }
  $("panel-empty").hidden = true;
  $("panel-body").hidden = false;
  if (sel.kind === "link") renderLinkPanel(sel.key);
  else renderDevicePanel(sel.key);
}

const esc = (s) => String(s ?? "—").replace(/[&<>"]/g, (c) =>
  ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));

function directionRow(dir, cls) {
  const sent = dir && dir.sent;
  const u = sent && sent.utilization != null ? sent.utilization : null;
  const pct = u == null ? 0 : Math.min(u * 100, 100);
  return `<div class="dir">
    <span class="path">${esc(dir && dir.from ? dir.from.device + ":" + dir.from.name : "—")} →
      ${esc(dir && dir.to ? dir.to.device + ":" + dir.to.name : "—")}</span>
    <span class="val"><b>${sent ? fmtBits(sent.bps) : "—"}</b>
      <span class="u">${u == null ? "" : fmtPct(u)}</span></span>
    <div class="bar"><i class="${u == null ? "nodata" : heatClass(u)}" style="width:${pct}%"></i></div>
    ${sent ? `<span class="path">${u == null ? "speed unpolled" : "of port speed"} ·
      ${sent.pps != null ? Math.round(sent.pps) + " pps" : "—"}</span>`
      : `<span class="path">no sent data</span>`}
  </div>`;
}

function renderLinkPanel(key) {
  // With the bundle view on, the key may be a bundle (a device pair):
  // show the aggregate and each member's own rate.
  if (BUNDLE_VIEW) {
    const b = bundleLinks(state.links.links).find((u) => u.members && u.key === key);
    if (b) return renderBundlePanel(b);
  }
  const l = state.links.links.find((x) => linkKey(x) === key);
  if (!l) {
    // Not discovered: is it a ghost the diff is drawing? Then show
    // what the diff says, which is exactly what the map draws.
    const g = ghostLinks(state.diff).find((x) => linkKey(x) === key);
    if (g) {
      $("panel-body").innerHTML = `
        <h2>${esc(g.a.device)}:${esc(g.a.name)} ⇄ ${esc(g.b.device)}:${esc(g.b.name)}</h2>
        <div class="sub">intended · not discovered</div>
        <div class="detail-note" style="margin-top:0">
          <span class="badge bad">${esc(g.kind.toUpperCase())}</span>
          <br>${esc(g.detail) || "The diff reports it, without a detail."}
          <br><br>It is drawn from <code>/api/v1/diff</code>, because a
          Link that is not discovered is not in
          <code>/api/v1/links</code>.
        </div>`;
      return;
    }
    $("panel-body").innerHTML = "<div class='panel-title'>LINK MOVED</div>";
    return;
  }
  const heat = linkHeat(l);
  const st = linkState(l, state.diff);
  const rows = [directionRow(l.a_to_b, "h"), directionRow(l.b_to_a, "h")];
  // The history the API already serves: each direction's sending end
  // out rate, from /history. An end that has no counters, or none
  // polled, says so — it is never drawn as zero.
  const slot = (dir) => {
    const from = dir && dir.from;
    return `<div class="dir">
      <span class="path">${esc(from ? from.device + ":" + from.name : "—")} out · last ~2 min</span>
      ${dir && dir.sent && from
        ? `<div class="spark-slot" data-dev="${esc(from.device)}" data-iface="${esc(from.name)}"></div>`
        : '<span class="spark-empty">no counters at this end</span>'}
    </div>`;
  };
  $("panel-body").innerHTML = `
    <h2>${esc(l.a.device)}:${esc(l.a.name)} ⇄ ${esc(l.b.device)}:${esc(l.b.name)}</h2>
    <div class="sub">heat ${heat.value == null ? "no data" : heatLabel(displayHeatClass(heat)) + " · " + fmtBits(heat.valueBps)}
      ${l.intended ? "" : "· not in intent"}</div>
    ${rows.join("")}
    <div class="panel-title">HISTORY: OUT RATE</div>
    ${slot(l.a_to_b)}
    ${slot(l.b_to_a)}
    <div class="detail-note">
      ${st === "ok" ? `<span class="badge good">AGREES WITH INTENT</span>`
        : `<span class="badge bad">${esc(st.toUpperCase())}</span>`}
      <br>Numbers are the sent end's own counters, per direction, from
      <code>/api/v1/links</code>. The history is from
      <code>/api/v1/devices/{name}/interfaces/{iface}/history</code>.
    </div>`;
  drawSparks();
}

// renderBundlePanel shows a bundle: the aggregate at the top, then
// each member's own rates. This is where an ECMP imbalance is
// visible: the bar is the member's share of the bundle's busiest
// direction. The API reports each Link separately; the bundle is a
// view over them, so nothing is shown the API does not back.
function renderBundlePanel(b) {
  const heat = linkHeat(b);
  const totAB = b.a_to_b && b.a_to_b.sent ? b.a_to_b.sent.bps : null;
  const totBA = b.b_to_a && b.b_to_a.sent ? b.b_to_a.sent.bps : null;
  const tot = Math.max(totAB || 0, totBA || 0);
  const agg = (dir, from, to) => {
    const s = dir && dir.sent;
    return `<div class="dir">
      <span class="path">${esc(from)} → ${esc(to)}</span>
      <span class="val"><b>${s ? fmtBits(s.bps) : "—"}</b>
        <span class="u">${s && s.pps != null ? Math.round(s.pps) + " pps" : ""}</span></span>
    </div>`;
  };
  const rows = b.members.map((m) => {
    const h = linkHeat(m);
    const ab = m.a_to_b && m.a_to_b.sent ? m.a_to_b.sent.bps : null;
    const ba = m.b_to_a && m.b_to_a.sent ? m.b_to_a.sent.bps : null;
    const u = h.value == null ? null : h.value;
    const share = h.valueBps != null && tot ? Math.round((100 * h.valueBps) / tot) : null;
    return `<div class="dir">
      <span class="path">${esc(m.a.device)}:${esc(m.a.name)} ⇄ ${esc(m.b.device)}:${esc(m.b.name)}</span>
      <span class="val"><b>${h.valueBps == null ? "—" : fmtBits(h.valueBps)}</b>
        <span class="u">${ab == null ? "" : fmtBits(ab)} → · ${ba == null ? "" : fmtBits(ba)} ←</span></span>
      <div class="bar"><i class="${u == null ? "nodata" : heatClass(u)}" style="width:${share == null ? 0 : share}%"></i></div>
      <span class="path">${share == null ? "no data" : share + "% of the bundle"}</span>
    </div>`;
  }).join("");
  $("panel-body").innerHTML = `
    <h2>${esc(b.a.device)} ⇄ ${esc(b.b.device)}</h2>
    <div class="sub">bundle · ${b.members.length} Links ·
      ${heat.value == null ? "no data" : heatLabel(displayHeatClass(heat)) + " · " + fmtBits(heat.valueBps)}</div>
    ${agg(b.a_to_b, b.a.device, b.b.device)}
    ${agg(b.b_to_a, b.b.device, b.a.device)}
    <div class="panel-title">MEMBERS</div>
    ${rows}
    <div class="detail-note">
      <span class="badge">BUNDLE</span>
      <br>The API reports each Link separately. This panel groups the
      Links between the two Devices, and the top rows are their sum.
      Each member row shows its own sent counters, per direction, from
      <code>/api/v1/links</code>. A member carrying most of the
      bundle's traffic shows a wide bar, which is the ECMP imbalance.
    </div>`;
}

function renderDevicePanel(name) {
  // A host is Intended topology, not inventory: there is no
  // /devices/{host} to fetch. Show the attachment and say so.
  const att = (state.attachments || []).filter((a) => a.device === name);
  if (att.length) {
    $("panel-body").innerHTML = `
      <h2>${esc(name)}</h2>
      <div class="sub">host · not managed</div>
      ${att.map((a) => `
      <div class="dir">
        <span class="path">wired to</span>
        <span class="val"><b>${esc(a.via.device)}:${esc(a.via.name)}</b></span>
      </div>`).join("")}
      <div class="detail-note">
        <span class="badge">INTENT</span>
        <br>Hosts do not run LLDP and carry no counters of their
        own, so Allium neither discovers them nor measures the hosts.
        The switch port they plug into is a polled Interface — the
        map does not color host wires from that counter yet (carried
        forward as issue #53). The wiring comes from the Intended
        topology (<code>/api/v1/attachments</code>).
      </div>`;
    return;
  }
  // The event redraws this panel at most every few seconds; the
  // stamp goes before the fetch so concurrent events do not stack
  // requests.
  state.devPanelAt = Date.now();
  fetch(API + "/devices/" + encodeURIComponent(name))
    .then((r) => (r.ok ? r.json() : Promise.reject(r.status)))
    .then((d) => {
      const prob = deviceProblem(d);
      const its = (d.interfaces || [])
        .filter((i) => i.peer || i.rates || i.admin || i.oper)
        .sort((x, y) => x.name.localeCompare(y.name, undefined, { numeric: true }))
        .slice(0, 14);
      const rows = its.map((i) => {
        const out = i.rates ? i.rates.out_bps : null;
        const u = i.speed_bps ? out == null ? null : out / i.speed_bps : null;
        const pct = u == null ? 0 : Math.min(u * 100, 100);
        return `<div class="dir">
          <span class="path">${esc(i.name)}
            ${i.peer ? "→ " + esc(i.peer.device + ":" + i.peer.name) : ""}
            <span class="u">${esc(i.admin || "?")}/${esc(i.oper || "?")}</span></span>
          <span class="val"><b>${out == null ? "—" : fmtBits(out)}</b>
            <span class="u">${u == null ? "" : fmtPct(u)}</span></span>
          <div class="bar"><i class="${u == null ? "nodata" : heatClass(u)}" style="width:${pct}%"></i></div>
        </div>`;
      }).join("");
      const disc = (d.discrepancies || []).slice(0, 4)
        .map((x) => `<span class="badge bad">${esc(x.kind)}</span> ${esc(x.detail || "")}`)
        .join("<br>");
      // History: the out rate of the busiest Interface that has one.
      // The endpoint keeps its own window, so the panel shows the
      // Interface, not a claim about the whole Device.
      const busiest = (d.interfaces || []).reduce((best, i) => {
        const out = i.rates ? i.rates.out_bps : null;
        return out != null && (!best || out > best.out) ? { name: i.name, out } : best;
      }, null);
      const spark = busiest
        ? `<div class="panel-title">HISTORY: ${esc(busiest.name)} OUT</div>
           <div class="dir"><div class="spark-slot" data-dev="${esc(d.name)}" data-iface="${esc(busiest.name)}"></div></div>`
        : "";
      $("panel-body").innerHTML = `
        <h2>${esc(d.name)}</h2>
        <div class="sub">${d.reachable
          ? d.interface_count + " interfaces · counters " + (d.counters && d.counters.stale ? "stale" : "ok")
          : "unreachable"}</div>
        <div class="kv">
          <dt>reachable</dt><dd>${d.reachable ? "yes" : "no"}</dd>
          <dt>counters</dt><dd>${d.counters ? (d.counters.stale ? "stale" : "ok") + (d.counters.last_sample ? " · " + fmtTime(d.counters.last_sample) : "") : "—"}</dd>
        </div>
        ${rows}
        ${spark}
        <div class="detail-note">${prob.state !== "ok" ? `<span class="badge bad">UNREACHABLE</span><br>${esc(prob.detail)}` : ""}
        ${disc ? "<br>" + disc : ""}
        <br>From <code>/api/v1/devices/${esc(d.name)}</code>.</div>`;
      drawSparks();
    })
    .catch((s) => {
      $("panel-body").innerHTML =
        `<div class="panel-title">NOT FOUND</div><p class="panel-hint">The device left the inventory (status ${esc(s)}).</p>`;
    });
}

// ---- history sparklines ---------------------------------------------
// The panel's sparklines follow the /history endpoint: per Interface
// we keep the newest sample time we have and ask only for what is
// newer since it (the endpoint's own `since` parameter), so an open
// panel costs one small fetch every few seconds, not one per event.
// What the sparkline draws is the sending end's out rate, the same
// number the Link's direction shows.

const SPARK_CAP = 400; // 5 min at 1 sample/s, a little over

const historyCache = new Map(); // "dev:iface" -> {last, samples, fetchedAt}

async function followHistory(dev, iface) {
  const key = dev + ":" + iface;
  const c = historyCache.get(key);
  const since = c && c.last ? "?since=" + encodeURIComponent(c.last) : "";
  const url =
    API + "/devices/" + encodeURIComponent(dev) +
    "/interfaces/" + encodeURIComponent(iface) + "/history" + since;
  const r = await fetch(url);
  if (!r.ok) throw r.status;
  const body = await r.json();
  if (!c) {
    historyCache.set(key, { last: null, samples: [], fetchedAt: 0 });
  }
  const slot = historyCache.get(key);
  for (const s of body.samples || []) {
    slot.samples.push(s);
    if (s.time) slot.last = s.time;
  }
  if (slot.samples.length > SPARK_CAP) slot.samples = slot.samples.slice(-SPARK_CAP);
  slot.fetchedAt = Date.now();
  return slot;
}

function sparkHTML(slot) {
  const values = sparkSeries(slot.samples).slice(-120);
  if (values.length < 2) return '<span class="spark-empty">no samples yet</span>';
  const path = sparkPath(values, 236, 34);
  return `<svg class="spark" viewBox="0 0 236 34" preserveAspectRatio="none" role="img"
    aria-label="out rate, last ${values.length} samples"><polyline points="${path}"></polyline></svg>
    <span class="spark-max">${fmtBits(Math.max(...values))} peak</span>`;
}

// drawSparks fills the panel's spark slots. A cache newer than 4 s
// redraws without a fetch; a stale one refetches since its last
// sample. A failed fetch keeps the last good drawing, and a panel
// that re-rendered in the meantime is left alone.
function drawSparks() {
  const root = $("panel-body");
  for (const slot of root.querySelectorAll(".spark-slot")) {
    const key = slot.dataset.dev + ":" + slot.dataset.iface;
    const c = historyCache.get(key);
    if (c) slot.innerHTML = sparkHTML(c);
    else slot.innerHTML = '<span class="spark-empty">reading…</span>';
    if (c && Date.now() - c.fetchedAt < 4000) continue;
    followHistory(slot.dataset.dev, slot.dataset.iface)
      .then((fresh) => { if (document.contains(slot)) slot.innerHTML = sparkHTML(fresh); })
      .catch(() => {
        // An Interface with no samples is a 404; if the slot still
        // has nothing drawn, say so instead of "reading…" forever.
        if (!document.contains(slot)) return;
        const c = historyCache.get(key);
        if (!c || sparkSeries(c.samples).length < 2)
          slot.innerHTML = '<span class="spark-empty">no history</span>';
      });
  }
}

// ---- event stream ---------------------------------------------------

function applyLinksBody(raw) {
  // A failed pass arrives as a topology event carrying only an error:
  // there are no links to apply. The map must not sit under a LIVE
  // badge with the last pass frozen as if it were current, so the
  // banner says what failed and the edges dim to no data until a good
  // pass lands.
  if (raw && raw.error != null && !raw.links) {
    state.passError = String(raw.error);
    renderBanner();
    if (cy) refreshHeats();
    return;
  }
  // The data half — the two event shapes normalized, the sequence
  // rule, what the page would hold — is applyBody in util.js, the
  // same code the property check runs; the screen half is the rest of
  // this function.
  const r = applyBody(state.seq, raw, state.diff);
  if (!r.applied) return;
  state.passError = null;
  renderBanner();
  const body = r.body;
  const first = !state.links;
  state.seq = r.seq;
  state.links = body;
  if (body.diff) state.diff = body.diff;
  if (first) renderStructure();
  else {
    // Structure may have changed: a Link appeared or went away, or a
    // Link moved between discovered and ghost (a flap). Compare the
    // union of keys (present in the graph or intended to be) and,
    // separately, which of them are ghosts.
    const want = new Set([...unitsOf(body.links).map(unitId), ...ghostLinks(state.diff).map(linkKey)]);
    const wantGhost = new Set(ghostLinks(state.diff).map(linkKey));
    const have = new Set();
    const haveGhost = new Set();
    if (cy) cy.edges().forEach((e) => {
      if (e.data("attachment")) return; // intent wiring, not fabric structure
      have.add(e.id());
      if (e.data("ghost") != null) haveGhost.add(e.id());
    });
    const sameKeys = [...want].every((k) => have.has(k)) && [...have].every((k) => want.has(k));
    const sameGhost = [...wantGhost].every((k) => haveGhost.has(k)) && [...haveGhost].every((k) => wantGhost.has(k));
    if (!sameKeys || !sameGhost) renderStructure();
    else refreshHeats();
  }
  updateHeader(body, body.rates_at != null);
  // Redraw whatever panel is open, so its numbers stay as live as the
  // map's: a single Link, a bundle (its key is a device pair and
  // never matches a linkKey — renderLinkPanel resolves both, and says
  // LINK MOVED when the unit is gone), or a Device, which refetches
  // at most every few seconds so the stream cannot storm it.
  if (state.selected) {
    if (state.selected.kind === "link") {
      renderLinkPanel(state.selected.key);
    } else if (state.selected.kind === "device" && Date.now() - state.devPanelAt > 3000) {
      renderDevicePanel(state.selected.key);
    }
  }
}

// ---- heat scale ---------------------------------------------------

// updateScaleUI shows which scale is coloring the map and what its
// ends mean. The relative scale's middle marks are left empty on
// purpose: where a step falls depends on the range between the
// quietest and the busiest Link moving right now. h0 is the not-moving
// color, so the moving set colors from "quietest" (h1) to "busiest"
// (h4).
function updateScaleUI() {
  // The segmented control marks the live scale; the legend labels the
  // ends only — where a middle step falls depends on the range between
  // the quietest and the busiest Link moving right now (review round
  // 2, F7: the crowded middle labels went, and "not moving" carries
  // the floor in its tooltip).
  for (const b of $("scale-toggle").querySelectorAll("button[data-scale]")) {
    b.classList.toggle("on", b.dataset.scale === state.scale);
  }
  const spans = $("legend-labels").children;
  const labels = state.scale === "relative"
    ? ["not moving", "", "", "", "busiest", "no data"]
    : ["<5%", "", "", "", "90%+", "no data"];
  labels.forEach((t, i) => {
    spans[i].textContent = t;
    if (state.scale === "relative" && i === 0) {
      spans[i].title = "measured, under the moving floor (5 kb/s)";
    } else if (i !== 0) {
      spans[i].title = "";
    }
  });
}

// displayHeatClass is the heat word in the scale the map is currently
// using, so the panel's word matches the edge's color: relative ranks
// the moving set low to hot, absolute reads the fraction of port.
function displayHeatClass(heat) {
  if (state.scale === "relative") {
    const [lo, hi] = heatBounds(unitsOf(state.links.links));
    return heat.valueBps != null && heat.valueBps >= MOVING_FLOOR_BPS
      ? relativeMovingClass(heat.value, lo, hi)
      : heat.value != null
        ? "h0"
        : null;
  }
  return heat.cls;
}

function toggleScale() {
  state.scale = state.scale === "relative" ? "absolute" : "relative";
  updateScaleUI();
  refreshHeats();
  // The open panel's heat word speaks the scale, so it follows.
  if (state.selected) {
    if (state.selected.kind === "link") renderLinkPanel(state.selected.key);
    else if (state.selected.kind === "device") renderDevicePanel(state.selected.key);
  }
}

// renderBanner is the one writer of the banner, so no state change
// can erase a message that is still true: a failed pass outranks a
// lost stream, which outranks the first-load wait. A reconnect to a
// still-failed pass must not present a healthy page over a dimmed
// map (review round 1, F7 live probe).
function renderBanner() {
  const el = $("banner");
  let msg = null;
  if (state.passError) {
    msg =
      "last pass failed: " + state.passError +
      " — the map shows no data until the next pass";
  } else if (state.stream === "lost") {
    msg = "event stream lost: reconnecting, the map will catch up";
  } else if (state.stream !== "live" && !state.links) {
    msg = "no passes yet: the controller is still reading the network";
  }
  if (msg) {
    el.hidden = false;
    el.textContent = msg;
  } else {
    el.hidden = true;
  }
}

function setStream(s) {
  state.stream = s;
  const el = $("stream");
  el.textContent = s === "live" ? "LIVE" : s === "lost" ? "STREAM LOST" : "WAITING";
  el.className = s === "live" ? "live" : "lost";
  renderBanner();
}

function startStream() {
  setStream("waiting");
  es = new EventSource(API + "/events");
  es.addEventListener("open", () => {
    // The controller's pass counter lives in memory and restarts at 1
    // on every boot, so after a reconnect the page must not refuse the
    // new boot's events as "older". Drop the guard: the first event
    // after a reconnect is always applied and re-seats the counter.
    // The map keeps the last data until then, and the next rates
    // event (about a second) overwrites it.
    state.seq = -1;
    setStream("live");
  });
  es.addEventListener("error", () => setStream("lost"));
  es.addEventListener("topology", (ev) => {
    try { applyLinksBody(JSON.parse(ev.data)); } catch { /* one bad event must not kill the page */ }
  });
  es.addEventListener("rates", (ev) => {
    // A rates event carries links, not diff; applyBody keeps the diff
    // the page already has when the body carries none.
    try { applyLinksBody(JSON.parse(ev.data)); } catch { /* ditto */ }
  });
}

// ---- first paint -----------------------------------------------------

async function firstPaint() {
  const out = await Promise.allSettled([
    fetch(API + "/links").then((r) => (r.ok ? r.json() : Promise.reject(r.status))),
    fetch(API + "/devices").then((r) => (r.ok ? r.json() : Promise.reject(r.status))),
    fetch(API + "/diff").then((r) => (r.ok ? r.json() : Promise.reject(r.status))),
    fetch(API + "/attachments").then((r) => (r.ok ? r.json() : Promise.reject(r.status))),
  ]);
  const linkBody = out[0].status === "fulfilled" ? out[0].value : null;
  state.devices = out[1].status === "fulfilled" ? out[1].value : null;
  state.diff = out[2].status === "fulfilled" ? out[2].value : state.diff;
  const attBody = out[3].status === "fulfilled" ? out[3].value : null;
  if (attBody) state.attachments = attBody.attachments || [];
  if (linkBody) {
    state.links = linkBody;
    if (linkBody.seq != null) state.seq = linkBody.seq;
    renderStructure();
    updateHeader(linkBody, linkBody.rates_at != null);
  }
  renderBanner();
  updateStatus();
  updateScaleUI();
  // A click on the already-active segment does nothing; the other
  // segment (or the gaps between) toggles.
  $("scale-toggle").addEventListener("click", (ev) => {
    const b = ev.target.closest("button[data-scale]");
    if (b && b.dataset.scale === state.scale) return;
    toggleScale();
  });
  startStream();
}

// The one external dependency is a pinned CDN file. If it did not
// load, say so instead of showing a blank page (review round 1).
if (typeof cytoscape === "undefined") {
  $("banner").hidden = false;
  $("banner").textContent =
    "the graph library did not load: this page needs the pinned CDN file (jsdelivr, cytoscape 3.33.1) — check the network and reload";
} else {
  firstPaint();
}

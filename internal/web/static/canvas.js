// Circuit Whiteboard canvas: renders the workspace as SVG, handles editing
// (place, move, rotate, wire) through the REST API, and applies live
// operations from the server-sent event stream. Panels around the canvas are
// htmx fragments; this file only signals them with DOM events.
(function () {
  "use strict";
  const CW = window.CW;
  const body = document.body;
  const WS = body.dataset.workspace;
  const SVGNS = "http://www.w3.org/2000/svg";
  const GRID = 20;

  const $ = (s, r) => (r || document).querySelector(s);
  const svg = $("#canvas");
  const viewport = $("#viewport");
  const gWires = $("#wires");
  const gComps = $("#comps");
  const gTitles = $("#titles");
  const gOverlay = $("#overlay");
  viewport.insertBefore($("#grid"), viewport.firstChild); // grid pans/zooms with content
  const tooltip = $("#tooltip");

  const S = {
    rev: Number(body.dataset.revision) || 0,
    name: "",
    types: new Map(),
    comps: new Map(),
    wires: new Map(),
    tomb: new Map(), // deleted entity id -> revision
    applied: new Set(),
    nets: { byPin: new Map(), list: [] },
    sel: null, // {kind:'c'|'w', id}
    view: { x: 0, y: 0, k: 1 },
    warnPins: [],
  };

  // ---------- helpers ----------
  const el = (tag, attrs, parent) => {
    const e = document.createElementNS(SVGNS, tag);
    for (const k in attrs || {}) if (attrs[k] !== undefined && attrs[k] !== null) e.setAttribute(k, attrs[k]);
    if (parent) parent.appendChild(e);
    return e;
  };
  const snap = (v) => Math.round(v / GRID) * GRID;
  const esc = (s) => String(s).replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c]));

  async function api(method, path, data, quiet) {
    const r = await fetch("/api/v1/workspaces/" + WS + path, {
      method,
      headers: Object.assign({ "Content-Type": "application/json" }, CW.headers()),
      body: data === undefined ? undefined : JSON.stringify(data),
    });
    const j = r.status === 204 ? null : await r.json().catch(() => null);
    if (!r.ok) {
      const msg = j && j.error ? j.error.message : r.status + " " + r.statusText;
      if (!quiet) CW.toast(msg, "error");
      if (r.status === 404 || r.status === 409) resync();
      const err = new Error(msg);
      err.status = r.status;
      throw err;
    }
    if (j && j.operation) applyOp(j.operation, true);
    return j;
  }

  // ---------- geometry (mirrors internal/circuit/layout.go) ----------
  function typeOf(c) {
    return S.types.get(c.type) || { id: c.type, name: c.type + " (missing)", width: 80, height: 60, pins: [], props: [] };
  }
  function size(t, rot) { return rot === 90 || rot === 270 ? [t.height, t.width] : [t.width, t.height]; }
  function rotateVec(dx, dy, rot) {
    switch (rot) {
      case 90: return [-dy, dx];
      case 180: return [-dx, -dy];
      case 270: return [dy, -dx];
      default: return [dx, dy];
    }
  }
  function pinLocal(t, p) {
    switch (p.side) {
      case "l": return [0, p.offset];
      case "r": return [t.width, p.offset];
      case "t": return [p.offset, 0];
      default: return [p.offset, t.height];
    }
  }
  function pinPos(c, pinId) {
    const t = typeOf(c);
    const p = t.pins.find((x) => x.id === pinId);
    if (!p) return { x: c.x, y: c.y, dx: 0, dy: 0 };
    const [lx, ly] = pinLocal(t, p);
    const [dx, dy] = rotateVec(lx - t.width / 2, ly - t.height / 2, c.rotation || 0);
    const [bw, bh] = size(t, c.rotation || 0);
    const dir = { l: [-1, 0], r: [1, 0], t: [0, -1], b: [0, 1] }[p.side] || [0, 0];
    const [ox, oy] = rotateVec(dir[0], dir[1], c.rotation || 0);
    return { x: c.x + bw / 2 + dx, y: c.y + bh / 2 + dy, dx: ox, dy: oy, pin: p };
  }
  // side a pin faces after rotating the part clockwise by rot
  const SIDES = ["l", "t", "r", "b"];
  function effSide(side, rot) {
    const i = SIDES.indexOf(side);
    return i < 0 ? side : SIDES[(i + (rot || 0) / 90) % 4];
  }
  const pinsOf = new Map(); // component id -> its pins as seen on screen (part tooltip)
  function toWorld(evt) {
    const r = svg.getBoundingClientRect();
    return { x: (evt.clientX - r.left - S.view.x) / S.view.k, y: (evt.clientY - r.top - S.view.y) / S.view.k };
  }
  function applyView() {
    viewport.setAttribute("transform", `translate(${S.view.x} ${S.view.y}) scale(${S.view.k})`);
  }

  // ---------- rendering ----------
  const mainProps = ["resistance", "capacitance", "color", "voltage"];
  function renderComp(c) {
    let g = gComps.querySelector(`.comp[data-id="${c.id}"]`);
    if (!g) {
      g = el("g", { class: "comp", "data-id": c.id }, gComps);
    }
    g.replaceChildren();
    const t = typeOf(c);
    const rot = c.rotation || 0;
    const [bw, bh] = size(t, rot);
    // The symbol (body, pins, pin labels) rotates; the title and property
    // value are drawn upright in the rotated bounding box's coordinates
    // (0..bw, 0..bh) so they never read upside down.
    g.setAttribute("transform", `translate(${c.x} ${c.y})`);
    const turn = `translate(${bw / 2} ${bh / 2}) rotate(${rot}) translate(${-t.width / 2} ${-t.height / 2})`;
    // hand-drawn body (seeded by id, so it never jitters) under an exact,
    // transparent rect that stays the hit and selection target
    const sym = el("g", { class: "symbol", transform: turn }, g);
    const sk = CWSketch.body(c.id, t.width, t.height, t.color || "#64748b");
    const sg = el("g", { class: "sketch" }, sym);
    el("path", { class: "fill", d: sk.fill, fill: sk.fillColor }, sg);
    for (const d of sk.stroke) el("path", { class: "stroke", d, stroke: sk.strokeColor }, sg);
    el("rect", { class: "body", width: t.width, height: t.height }, sym);
    const labels = el("g", { class: "labels" }, g);
    // title on its own bottom layer, so wires and bodies draw over it
    let tg = gTitles.querySelector(`.comp-title[data-id="${c.id}"]`);
    if (!tg) tg = el("g", { class: "comp-title", "data-id": c.id }, gTitles);
    tg.replaceChildren();
    tg.setAttribute("transform", `translate(${c.x} ${c.y})`);
    const title = el("text", { class: "title", x: bw / 2, y: -8, "text-anchor": "middle" }, tg);
    title.textContent = c.designator + " ";
    const ts = el("tspan", { class: "type" }, title);
    ts.textContent = t.name;
    const pv = mainProps.map((k) => c.props && c.props[k]).find(Boolean);
    if (pv) {
      const pt = el("text", { class: "prop", x: bw / 2, y: bh + 16, "text-anchor": "middle" }, labels);
      pt.textContent = pv;
    }
    // pins and their labels rotate with the body, as before; only the title
    // and the property value stay upright
    const pins = el("g", { class: "pins", transform: turn }, g);
    const wired = connectedPins();
    const placed = [];
    for (const p of t.pins) {
      const [x, y] = pinLocal(t, p);
      let lx = x + 8, ly = y + 3, anchor = "start";
      if (p.side === "r") { lx = x - 8; anchor = "end"; }
      if (p.side === "t") { lx = x; ly = y + 14; anchor = "middle"; }
      if (p.side === "b") { lx = x; ly = y - 7; anchor = "middle"; }
      if (t.height <= 40 && (p.side === "l" || p.side === "r")) { ly = y - 6; lx = p.side === "l" ? x - 4 : x + 4; anchor = p.side === "l" ? "end" : "start"; }
      let label = p.label || p.id;
      if (label.length > 14) label = label.slice(0, 13) + "…";
      const tx = el("text", { class: "pin-label", x: lx, y: ly, "text-anchor": anchor }, pins);
      tx.textContent = label;
      el("circle", { class: `pin role-${p.role}${wired.has(c.id + "." + p.id) ? " connected" : ""}`, "data-pin": p.id, cx: x, cy: y, r: 4 }, pins);
      const pp = pinPos(c, p.id);
      placed.push({ label, side: effSide(p.side, rot), x: pp.x, y: pp.y });
    }
    pinsOf.set(c.id, placed);
    if (S.sel && S.sel.kind === "c" && S.sel.id === c.id) g.classList.add("selected");
    return g;
  }

  let _wiredCache = null;
  function connectedPins() {
    if (_wiredCache) return _wiredCache;
    const s = new Set();
    for (const w of S.wires.values()) { s.add(w.a.instance + "." + w.a.pin); s.add(w.b.instance + "." + w.b.pin); }
    _wiredCache = s;
    return s;
  }

  function wireColor(w) {
    if (w.color) return w.color;
    const roles = [w.a, w.b].map((e) => {
      const c = S.comps.get(e.instance);
      const p = c && typeOf(c).pins.find((x) => x.id === e.pin);
      return p ? p.role : "";
    });
    if (roles.includes("ground")) return "var(--wire-ground)";
    if (roles.includes("power-in") || roles.includes("power-out")) return "var(--wire-power)";
    return "var(--wire-signal)";
  }

  // ---------- obstacle-avoiding wire routing ----------
  // Wires without manual bends are routed orthogonally around every part's
  // body (inflated by CLEAR) with A* over a sparse grid whose lines are the
  // obstacle edges plus the wire's own endpoints. Bends cost extra so routes
  // stay simple; if no detour exists the simple Z route is used.
  const STUB = 16, CLEAR = 10, BEND = 40, REGION = 240, LANE = 8, OVERLAP = 3;
  // last routed path of each wire, so other wires avoid running on top of it
  const routed = new Map();
  function obstacleRects() {
    const out = [];
    for (const c of S.comps.values()) {
      const [bw, bh] = size(typeOf(c), c.rotation || 0);
      out.push({ x1: c.x - CLEAR, y1: c.y - CLEAR, x2: c.x + bw + CLEAR, y2: c.y + bh + CLEAR });
    }
    return out;
  }
  const inside = (o, p) => p[0] > o.x1 && p[0] < o.x2 && p[1] > o.y1 && p[1] < o.y2;
  // segment (axis-aligned) passes through the open interior of o
  function hits(o, x1, y1, x2, y2) {
    if (y1 === y2) return y1 > o.y1 && y1 < o.y2 && Math.max(x1, x2) > o.x1 && Math.min(x1, x2) < o.x2;
    return x1 > o.x1 && x1 < o.x2 && Math.max(y1, y2) > o.y1 && Math.min(y1, y2) < o.y2;
  }
  // other wires' segments indexed by line: horizontal by y, vertical by x, as [lo, hi]
  function segIndex(segs) {
    const hSeg = new Map(), vSeg = new Map();
    const add = (m, k, lo, hi) => { let l = m.get(k); if (!l) m.set(k, (l = [])); l.push([lo, hi]); };
    for (const [p, q] of segs) {
      if (p[1] === q[1]) add(hSeg, p[1], Math.min(p[0], q[0]), Math.max(p[0], q[0]));
      else if (p[0] === q[0]) add(vSeg, p[0], Math.min(p[1], q[1]), Math.max(p[1], q[1]));
    }
    const overlaps = (l, a, b) => !!l && l.some(([lo, hi]) => hi > Math.min(a, b) && lo < Math.max(a, b));
    return (x1, y1, x2, y2) => (y1 === y2 ? overlaps(hSeg.get(y1), x1, x2) : overlaps(vSeg.get(x1), y1, y2));
  }
  // lanes: extra candidate lines {x: Set, y: Set} beside wires this route overlapped
  function astar(a1, adir, b1, bdir, obs, bounds, onSeg, lanes) {
    const xsSet = new Set([a1[0], b1[0], (a1[0] + b1[0]) / 2, ...lanes.x]);
    const ysSet = new Set([a1[1], b1[1], (a1[1] + b1[1]) / 2, ...lanes.y]);
    for (const o of obs) { xsSet.add(o.x1); xsSet.add(o.x2); ysSet.add(o.y1); ysSet.add(o.y2); }
    const inB = (v, lo, hi) => v >= lo && v <= hi;
    const xs = [...xsSet].filter((x) => !bounds || inB(x, bounds.x1, bounds.x2)).sort((p, q) => p - q);
    const ys = [...ysSet].filter((y) => !bounds || inB(y, bounds.y1, bounds.y2)).sort((p, q) => p - q);
    const nx = xs.length, ny = ys.length;
    const si = xs.indexOf(a1[0]), sj = ys.indexOf(a1[1]), ti = xs.indexOf(b1[0]), tj = ys.indexOf(b1[1]);
    if (si < 0 || sj < 0 || ti < 0 || tj < 0) return null;
    const rel = bounds ? obs.filter((o) => o.x2 > bounds.x1 && o.x1 < bounds.x2 && o.y2 > bounds.y1 && o.y1 < bounds.y2) : obs;
    // edge blocking caches: horizontal edge (i,j)->(i+1,j), vertical (i,j)->(i,j+1)
    const hBlk = new Int8Array(nx * ny).fill(-1), vBlk = new Int8Array(nx * ny).fill(-1);
    const blockedH = (i, j) => {
      const k = j * nx + i;
      if (hBlk[k] < 0) hBlk[k] = rel.some((o) => hits(o, xs[i], ys[j], xs[i + 1], ys[j])) ? 1 : 0;
      return hBlk[k] === 1;
    };
    const blockedV = (i, j) => {
      const k = j * nx + i;
      if (vBlk[k] < 0) vBlk[k] = rel.some((o) => hits(o, xs[i], ys[j], xs[i], ys[j + 1])) ? 1 : 0;
      return vBlk[k] === 1;
    };
    // edges lying on another wire's segment cost extra (onSeg)
    const DIRS = [[1, 0], [-1, 0], [0, 1], [0, -1]];
    const dirIdx = (d) => DIRS.findIndex((x) => x[0] === d[0] && x[1] === d[1]);
    const startD = Math.max(0, dirIdx(adir));
    const endD = Math.max(0, dirIdx([-bdir[0], -bdir[1]])); // arrive heading into the pin
    const N = nx * ny * 4;
    const g = new Float64Array(N).fill(Infinity), prev = new Int32Array(N).fill(-1);
    const h = (i, j) => Math.abs(xs[i] - xs[ti]) + Math.abs(ys[j] - ys[tj]);
    // binary heap of [f, state]
    const heap = [];
    const push = (f, s) => { heap.push([f, s]); let n = heap.length - 1; while (n > 0) { const p = (n - 1) >> 1; if (heap[p][0] <= heap[n][0]) break; [heap[p], heap[n]] = [heap[n], heap[p]]; n = p; } };
    const pop = () => { const top = heap[0], last = heap.pop(); if (heap.length) { heap[0] = last; let n = 0; for (;;) { const l = 2 * n + 1, r = l + 1; let m = n; if (l < heap.length && heap[l][0] < heap[m][0]) m = l; if (r < heap.length && heap[r][0] < heap[m][0]) m = r; if (m === n) break; [heap[m], heap[n]] = [heap[n], heap[m]]; n = m; } } return top; };
    const st = (i, j, d) => (j * nx + i) * 4 + d;
    const s0 = st(si, sj, startD);
    g[s0] = 0; push(h(si, sj), s0);
    let goal = -1;
    while (heap.length) {
      const [f, s] = pop();
      const d = s & 3, cell = s >> 2, i = cell % nx, j = (cell / nx) | 0;
      if (f - h(i, j) > g[s] + 1e-9) continue;
      if (i === ti && j === tj) {
        const extra = d === endD ? 0 : BEND;
        if (goal < 0 || g[s] + extra < g[goal] + (((goal & 3) === endD) ? 0 : BEND)) goal = s;
        if (extra === 0) break;
        continue;
      }
      for (let nd = 0; nd < 4; nd++) {
        if (nd === (d ^ 1)) continue; // no U-turns in place
        const [dx, dy] = DIRS[nd];
        const ni = i + dx, nj = j + dy;
        if (ni < 0 || nj < 0 || ni >= nx || nj >= ny) continue;
        if (dy === 0 ? blockedH(Math.min(i, ni), j) : blockedV(i, Math.min(j, nj))) continue;
        const ns = st(ni, nj, nd);
        const len = Math.abs(xs[ni] - xs[i]) + Math.abs(ys[nj] - ys[j]);
        const cost = g[s] + len + (nd === d ? 0 : BEND) + (onSeg(xs[i], ys[j], xs[ni], ys[nj]) ? len * OVERLAP : 0);
        if (cost < g[ns]) { g[ns] = cost; prev[ns] = s; push(cost + h(ni, nj), ns); }
      }
    }
    if (goal < 0) return null;
    const path = [];
    for (let s = goal; s >= 0; s = prev[s]) { const cell = s >> 2; path.push([xs[cell % nx], ys[(cell / nx) | 0]]); }
    return path.reverse();
  }
  function simplify(pts) {
    const out = [];
    for (const p of pts) {
      if (out.length && out[out.length - 1][0] === p[0] && out[out.length - 1][1] === p[1]) continue;
      if (out.length >= 2) {
        const q = out[out.length - 1], r = out[out.length - 2];
        if ((r[0] === q[0] && q[0] === p[0]) || (r[1] === q[1] && q[1] === p[1])) { out[out.length - 1] = p; continue; }
      }
      out.push(p);
    }
    return out;
  }
  function autoRoute(a, b, wireId) {
    const a1 = [a.x + a.dx * STUB, a.y + a.dy * STUB];
    const b1 = [b.x + b.dx * STUB, b.y + b.dy * STUB];
    // parts the stub ends sit in (overlapping parts) cannot be avoided; ignore them
    const obs = obstacleRects().filter((o) => !inside(o, a1) && !inside(o, b1));
    const bounds = {
      x1: Math.min(a1[0], b1[0]) - REGION, x2: Math.max(a1[0], b1[0]) + REGION,
      y1: Math.min(a1[1], b1[1]) - REGION, y2: Math.max(a1[1], b1[1]) + REGION,
    };
    const adir = [a.dx, a.dy], bdir = [b.dx, b.dy];
    const segs = [];
    for (const [id, pts] of routed) {
      if (id === wireId || !S.wires.has(id)) continue;
      for (let k = 1; k < pts.length; k++) segs.push([pts[k - 1], pts[k]]);
    }
    const onSeg = segIndex(segs);
    // Route; where the route still runs on top of another wire, add parallel
    // lanes beside those lines and try again (keeps the search grid small).
    const lanes = { x: new Set(), y: new Set() };
    // seed lanes beside wires passing close to the route's box, so a route can
    // run parallel to a neighbor instead of detouring around it
    const nb = { x1: Math.min(a1[0], b1[0]) - 4 * LANE, x2: Math.max(a1[0], b1[0]) + 4 * LANE, y1: Math.min(a1[1], b1[1]) - 4 * LANE, y2: Math.max(a1[1], b1[1]) + 4 * LANE };
    for (const [p, q] of segs) {
      if (Math.max(p[0], q[0]) < nb.x1 || Math.min(p[0], q[0]) > nb.x2 || Math.max(p[1], q[1]) < nb.y1 || Math.min(p[1], q[1]) > nb.y2) continue;
      if (p[0] === q[0]) { lanes.x.add(p[0] - LANE); lanes.x.add(p[0] + LANE); }
      else if (p[1] === q[1]) { lanes.y.add(p[1] - LANE); lanes.y.add(p[1] + LANE); }
    }
    let mid = null;
    for (let iter = 0; iter < 4; iter++) {
      const r = astar(a1, adir, b1, bdir, obs, bounds, onSeg, lanes) || astar(a1, adir, b1, bdir, obs, null, onSeg, lanes);
      if (!r) break;
      mid = r;
      let added = false;
      const lane = (set, v) => { for (const d of [LANE, -LANE, 2 * LANE, -2 * LANE]) if (!set.has(v + d)) { set.add(v + d); added = true; } };
      for (let k = 1; k < r.length; k++) {
        const [p, q] = [r[k - 1], r[k]];
        if (!onSeg(p[0], p[1], q[0], q[1])) continue;
        if (p[1] === q[1]) lane(lanes.y, p[1]); else lane(lanes.x, p[0]);
      }
      if (!added) break;
    }
    if (!mid) return null;
    return simplify([[a.x, a.y], ...mid, [b.x, b.y]]);
  }

  function routePoints(a, b, waypoints, wireId) {
    if (!(waypoints && waypoints.length) && (a.dx || a.dy) && (b.dx || b.dy)) {
      const r = autoRoute(a, b, wireId);
      if (r) return r;
    }
    const pts = [[a.x, a.y]];
    if (waypoints && waypoints.length) {
      for (const p of waypoints) pts.push([p.x, p.y]);
    } else {
      const stub = STUB;
      const a1 = [a.x + a.dx * stub, a.y + a.dy * stub];
      const b1 = [b.x + b.dx * stub, b.y + b.dy * stub];
      pts.push(a1);
      // turn at the midpoint, but never double back over the part a stub leaves from
      const away = (d, m, s1) => (d > 0 && m < s1) || (d < 0 && m > s1);
      if (a.dy === 0) {
        let mx = (a1[0] + b1[0]) / 2;
        if (away(a.dx, mx, a1[0])) mx = a1[0]; else if (away(b.dx, mx, b1[0])) mx = b1[0];
        pts.push([mx, a1[1]], [mx, b1[1]]);
      } else {
        let my = (a1[1] + b1[1]) / 2;
        if (away(a.dy, my, a1[1])) my = a1[1]; else if (away(b.dy, my, b1[1])) my = b1[1];
        pts.push([a1[0], my], [b1[0], my]);
      }
      pts.push(b1);
    }
    pts.push([b.x, b.y]);
    return pts;
  }
  const pathD = (pts) => "M" + pts.map((p) => p[0].toFixed(1) + " " + p[1].toFixed(1)).join(" L");

  function renderWire(w) {
    let g = gWires.querySelector(`.wire-g[data-id="${w.id}"]`);
    if (!g) g = el("g", { class: "wire-g", "data-id": w.id }, gWires);
    g.replaceChildren();
    const ca = S.comps.get(w.a.instance), cb = S.comps.get(w.b.instance);
    if (!ca || !cb) return g;
    const pts = routePoints(pinPos(ca, w.a.pin), pinPos(cb, w.b.pin), w.waypoints, w.id);
    routed.set(w.id, pts);
    const d = pathD(pts);
    // exact path for hit testing; hand-drawn stroke (exact vertices) for display
    el("path", { class: "wire-hit", d }, g);
    const sd = CWSketch.polyline(w.id, pts);
    el("path", { class: "wire-halo", d: sd }, g);
    el("path", { class: "wire", d: sd, stroke: CWSketch.displayColor(wireColor(w), "wire") }, g);
    for (const p of w.waypoints || []) el("circle", { class: "waypoint", cx: p.x, cy: p.y, r: 2.5 }, g);
    if (w.label) {
      const m = pts[Math.floor(pts.length / 2)];
      const t = el("text", { class: "wire-label", x: m[0] + 4, y: m[1] - 4 }, g);
      t.textContent = w.label;
    }
    if (S.sel && S.sel.kind === "w" && S.sel.id === w.id) g.classList.add("selected");
    return g;
  }

  function renderAll() {
    _wiredCache = null;
    gComps.replaceChildren();
    gTitles.replaceChildren();
    gWires.replaceChildren();
    for (const c of S.comps.values()) renderComp(c);
    routed.clear();
    for (const w of S.wires.values()) renderWire(w);
    highlightSelection();
    drawWarnings();
  }

  function renderWiresOf(compId) {
    for (const w of S.wires.values()) if (w.a.instance === compId || w.b.instance === compId) renderWire(w);
  }

  // ---------- state ----------
  async function loadAll() {
    const [ws, lib] = await Promise.all([
      fetch("/api/v1/workspaces/" + WS).then((r) => { if (!r.ok) throw new Error(r.status); return r.json(); }),
      fetch("/api/v1/library").then((r) => r.json()),
    ]);
    S.types = new Map(lib.components.map((t) => [t.id, t]));
    S.comps = new Map(ws.components.map((c) => [c.id, c]));
    S.wires = new Map(ws.wires.map((w) => [w.id, w]));
    S.tomb.clear();
    S.rev = ws.revision;
    S.name = ws.name;
    if (S.sel && !(S.sel.kind === "c" ? S.comps.has(S.sel.id) : S.wires.has(S.sel.id))) select(null);
    setRevision(ws.revision);
    renderAll();
    refreshNets();
  }

  async function reloadLibrary() {
    const lib = await fetch("/api/v1/library").then((r) => r.json());
    S.types = new Map(lib.components.map((t) => [t.id, t]));
  }

  let resyncing = null;
  function resync() {
    if (!resyncing) resyncing = loadAll().finally(() => { resyncing = null; signalRevision(); });
    return resyncing;
  }

  function setRevision(r) {
    $("#rev-badge").textContent = "r" + r;
  }

  function entityRev(e) { return (e && e.lastRevision) || 0; }

  // applyOp applies an operation idempotently (from our own write response or the stream).
  function applyOp(op, own) {
    if (S.applied.has(op.revision)) return;
    S.applied.add(op.revision);
    body.dispatchEvent(new CustomEvent("cw:op", { detail: { op, own } }));
    const touched = [];
    let needLib = false;
    for (const ch of op.changes || []) {
      if (ch.entity === "component") {
        const cur = S.comps.get(ch.id);
        if (ch.kind === "delete") {
          if (!cur || entityRev(cur) <= op.revision) { S.comps.delete(ch.id); S.tomb.set(ch.id, op.revision); removeEl(".comp", ch.id); }
        } else if (ch.component) {
          if ((S.tomb.get(ch.id) || 0) > op.revision) continue;
          if (cur && entityRev(cur) > op.revision) continue;
          S.comps.set(ch.id, ch.component);
          if (!S.types.has(ch.component.type)) needLib = true;
          touched.push({ kind: "c", id: ch.id, add: ch.kind === "add" });
        }
      } else if (ch.entity === "wire") {
        const cur = S.wires.get(ch.id);
        if (ch.kind === "delete") {
          if (!cur || entityRev(cur) <= op.revision) { S.wires.delete(ch.id); S.tomb.set(ch.id, op.revision); removeEl(".wire-g", ch.id); }
        } else if (ch.wire) {
          if ((S.tomb.get(ch.id) || 0) > op.revision) continue;
          if (cur && entityRev(cur) > op.revision) continue;
          S.wires.set(ch.id, ch.wire);
          touched.push({ kind: "w", id: ch.id, add: ch.kind === "add" });
        }
      } else if (ch.entity === "workspace" && ch.workspace) {
        S.name = ch.workspace.name;
        $("#ws-name").textContent = ch.workspace.name;
        document.title = ch.workspace.name + " · Circuit Whiteboard";
      }
    }
    if (op.revision > S.rev) { S.rev = op.revision; setRevision(S.rev); }
    const finish = () => {
      _wiredCache = null;
      // re-render touched parts (pins' connected state may change) and all wires
      const compIds = new Set(touched.filter((t) => t.kind === "c").map((t) => t.id));
      for (const t of touched) if (t.kind === "w") { const w = S.wires.get(t.id); if (w) { compIds.add(w.a.instance); compIds.add(w.b.instance); } }
      for (const id of compIds) { const c = S.comps.get(id); if (c) renderComp(c); }
      gWires.replaceChildren();
      routed.clear();
      for (const w of S.wires.values()) renderWire(w);
      highlightSelection();
      drawWarnings();
      const mine = own || (op.actor && op.actor.kind === "human" && op.actor.name === CW.name());
      if (!mine) flash(touched, op.actor);
      if (S.sel && touched.some((t) => t.kind === S.sel.kind && t.id === S.sel.id) && !mine) loadProps();
      if (S.sel && !(S.sel.kind === "c" ? S.comps.has(S.sel.id) : S.wires.has(S.sel.id))) select(null);
      signalRevision();
    };
    if (needLib) reloadLibrary().then(finish); else finish();
  }

  CW.applyOp = applyOp; // the breadboard view reports its own writes

  function removeEl(sel, id) {
    const e = (sel === ".comp" ? gComps : gWires).querySelector(`${sel}[data-id="${id}"]`);
    if (e) e.remove();
    if (sel === ".comp") { gTitles.querySelector(`.comp-title[data-id="${id}"]`)?.remove(); pinsOf.delete(id); }
  }

  // flash highlights entities changed by someone else and labels them.
  function flash(touched, actor) {
    if (!touched.length || !actor) return;
    const verb = touched.every((t) => t.add) ? "added" : "changed";
    const tagText = `${verb} by ${actor.name}`;
    let labeled = 0;
    for (const t of touched) {
      const g = t.kind === "c" ? gComps.querySelector(`.comp[data-id="${t.id}"]`) : gWires.querySelector(`.wire-g[data-id="${t.id}"]`);
      if (!g) continue;
      g.classList.remove("flash"); void g.getBBox(); g.classList.add("flash");
      setTimeout(() => g.classList.remove("flash"), 3800);
      if (labeled < 6) {
        let x, y;
        if (t.kind === "c") { const c = S.comps.get(t.id); x = c.x; y = c.y - 28; }
        else { const b = g.getBBox(); x = b.x + b.width / 2; y = b.y - 6; }
        actorTag(x, y, tagText, actor.kind === "agent");
        labeled++;
      }
    }
    if (actor.kind === "agent") CW.toast(`${actor.name} ${verb} ${touched.length} item${touched.length > 1 ? "s" : ""}`, "agent");
  }
  function actorTag(x, y, text, agent) {
    const g = el("g", { class: "actor-tag", transform: `translate(${x} ${y})` }, gOverlay);
    const t = el("text", { x: 6, y: 13 }, g);
    t.textContent = text;
    const w = t.getComputedTextLength ? t.getComputedTextLength() + 12 : 100;
    const r = el("rect", { width: w, height: 18, rx: 9 }, null);
    if (!agent) { r.style.fill = "var(--accent-soft)"; r.style.stroke = "var(--accent)"; }
    g.insertBefore(r, t);
    setTimeout(() => g.remove(), 4000);
  }

  // signalRevision lets htmx panels refresh (debounced) and refreshes nets.
  let sigTimer = null;
  function signalRevision() {
    clearTimeout(sigTimer);
    sigTimer = setTimeout(() => {
      body.dispatchEvent(new CustomEvent("cw:revision", { bubbles: true, detail: { revision: S.rev } }));
      refreshNets();
      // the workspace summary (no selection) shows counts: refresh unless the user is typing in it
      if (!S.sel && !$("#props-panel").contains(document.activeElement)) loadProps();
    }, 250);
  }

  async function refreshNets() {
    try {
      const nl = await fetch("/api/v1/workspaces/" + WS + "/netlist").then((r) => r.json());
      const byPin = new Map();
      for (const n of nl.nets || []) for (const p of n.pins) byPin.set(p.instanceId + "." + p.pin, n.name);
      // internal-net siblings of wired pins
      for (const c of S.comps.values()) {
        const t = typeOf(c);
        const groups = {};
        for (const p of t.pins) if (p.internalNet) (groups[p.internalNet] = groups[p.internalNet] || []).push(p.id);
        for (const ids of Object.values(groups)) {
          const net = ids.map((id) => byPin.get(c.id + "." + id)).find(Boolean);
          if (net) for (const id of ids) if (!byPin.has(c.id + "." + id)) byPin.set(c.id + "." + id, net);
        }
      }
      S.nets = { byPin, list: nl.nets || [] };
      highlightSelection();
    } catch (e) { /* panel refresh will retry next revision */ }
  }

  // ---------- selection & highlight ----------
  function select(sel) {
    S.sel = sel;
    highlightSelection();
    loadProps();
    showTab("props");
  }
  function loadProps() {
    const q = S.sel ? "?sel=" + (S.sel.kind + ":" + S.sel.id) : "";
    htmx.ajax("GET", `/whiteboard/${WS}/panel/props${q}`, { target: "#props-panel", swap: "innerHTML" });
  }
  function highlightSelection(extraPins) {
    svg.querySelectorAll(".selected").forEach((e) => e.classList.remove("selected"));
    svg.querySelectorAll(".net-hl").forEach((e) => e.classList.remove("net-hl"));
    let pins = new Set(extraPins || []);
    if (S.sel) {
      const sel = S.sel.kind === "c" ? gComps.querySelector(`.comp[data-id="${S.sel.id}"]`) : gWires.querySelector(`.wire-g[data-id="${S.sel.id}"]`);
      if (sel) sel.classList.add("selected");
      if (S.sel.kind === "w") {
        const w = S.wires.get(S.sel.id);
        const net = w && S.nets.byPin.get(w.a.instance + "." + w.a.pin);
        if (w) { pins.add(w.a.instance + "." + w.a.pin); pins.add(w.b.instance + "." + w.b.pin); }
        if (net) for (const [k, v] of S.nets.byPin) if (v === net) pins.add(k);
      }
    }
    if (!pins.size) return;
    for (const w of S.wires.values()) {
      if (pins.has(w.a.instance + "." + w.a.pin) || pins.has(w.b.instance + "." + w.b.pin)) {
        const g = gWires.querySelector(`.wire-g[data-id="${w.id}"]`);
        if (g) g.classList.add("net-hl");
      }
    }
    for (const k of pins) {
      const [cid, pid] = splitKey(k);
      const c = gComps.querySelector(`.comp[data-id="${cid}"] .pin[data-pin="${CSS.escape(pid)}"]`);
      if (c) c.classList.add("net-hl");
    }
  }
  function splitKey(k) { const i = k.indexOf("."); return [k.slice(0, i), k.slice(i + 1)]; }

  function drawWarnings() {
    gOverlay.querySelectorAll(".warn-mark").forEach((e) => e.remove());
    for (const ref of S.warnPins) {
      const [des, pin] = splitKey(ref);
      const c = [...S.comps.values()].find((x) => x.designator === des);
      if (!c) continue;
      const p = pinPos(c, pin);
      const mg = el("g", { class: "warn-mark" }, gOverlay);
      for (const d of CWSketch.ellipse(ref, p.x, p.y, 20, 18)) el("path", { d }, mg);
    }
  }

  // ---------- edits ----------
  function selectedComp() { return S.sel && S.sel.kind === "c" ? S.comps.get(S.sel.id) : null; }
  async function placeAt(type, wx, wy) {
    const t = S.types.get(type);
    if (!t) return;
    const res = await api("POST", "/components", { type, x: snap(wx - t.width / 2), y: snap(wy - t.height / 2) });
    if (res && res.component) select({ kind: "c", id: res.component.id });
  }
  async function deleteSelection() {
    if (!S.sel) return;
    const s = S.sel;
    select(null);
    await api("DELETE", (s.kind === "c" ? "/components/" : "/wires/") + s.id).catch(() => {});
  }
  async function rotateSelection() {
    const c = selectedComp();
    if (c) await api("PATCH", "/components/" + c.id, { rotation: ((c.rotation || 0) + 90) % 360 }).catch(() => {});
  }
  async function duplicateSelection() {
    const c = selectedComp();
    if (!c) return;
    const res = await api("POST", "/components", { type: c.type, x: c.x + 40, y: c.y + 40, rotation: c.rotation, props: c.props }).catch(() => null);
    if (res && res.component) select({ kind: "c", id: res.component.id });
  }

  // ---------- pointer interaction ----------
  let drag = null; // {kind:'move'|'pan'|'wire', ...}
  let wiring = null; // {from:{instance,pin}, points:[], mode:'drag'|'click', rubber}

  function pinTarget(target) {
    const pin = target.closest && target.closest(".pin");
    if (!pin) return null;
    const g = pin.closest(".comp");
    return { instance: g.dataset.id, pin: pin.dataset.pin };
  }

  function startWire(from) {
    wiring = { from, points: [], mode: "drag", rubber: el("path", { class: "rubber" }, gOverlay) };
    svg.classList.add("wiring");
  }
  function updateRubber(w) {
    if (!wiring) return;
    const c = S.comps.get(wiring.from.instance);
    if (!c) return cancelWire();
    const a = pinPos(c, wiring.from.pin);
    const pts = [[a.x, a.y], ...wiring.points.map((p) => [p.x, p.y]), [w.x, w.y]];
    wiring.rubber.setAttribute("d", pathD(pts));
  }
  function cancelWire() {
    if (wiring) wiring.rubber.remove();
    wiring = null;
    svg.classList.remove("wiring");
  }
  async function finishWire(to) {
    const wv = wiring;
    cancelWire();
    if (!to || (to.instance === wv.from.instance && to.pin === wv.from.pin)) return;
    const res = await api("POST", "/wires", { a: wv.from, b: to, waypoints: wv.points.length ? wv.points : undefined }).catch(() => null);
    if (res && res.wire) select({ kind: "w", id: res.wire.id });
  }

  svg.addEventListener("pointerdown", (e) => {
    if (e.button !== 0 && e.button !== 1) return;
    svg.focus({ preventScroll: true });
    const w = toWorld(e);
    const pt = pinTarget(e.target);
    if (wiring && wiring.mode === "click") {
      if (pt) finishWire(pt);
      else { wiring.points.push({ x: snap(w.x), y: snap(w.y) }); updateRubber(w); }
      e.preventDefault();
      return;
    }
    if (pt && e.button === 0) {
      startWire(pt);
      drag = { kind: "wire", sx: e.clientX, sy: e.clientY, moved: false };
      svg.setPointerCapture(e.pointerId);
      e.preventDefault();
      return;
    }
    const comp = e.target.closest && e.target.closest(".comp");
    if (comp && e.button === 0) {
      const c = S.comps.get(comp.dataset.id);
      if (!S.sel || S.sel.id !== c.id) select({ kind: "c", id: c.id });
      drag = { kind: "move", id: c.id, wx: w.x, wy: w.y, ox: c.x, oy: c.y, moved: false };
      svg.setPointerCapture(e.pointerId);
      e.preventDefault();
      return;
    }
    const wire = e.target.closest && e.target.closest(".wire-g");
    if (wire && e.button === 0) {
      select({ kind: "w", id: wire.dataset.id });
      return;
    }
    // background: pan
    if (S.sel) select(null);
    drag = { kind: "pan", sx: e.clientX, sy: e.clientY, vx: S.view.x, vy: S.view.y };
    svg.classList.add("panning");
    svg.setPointerCapture(e.pointerId);
  });

  let lastCursor = 0;
  svg.addEventListener("pointermove", (e) => {
    const w = toWorld(e);
    if (Date.now() - lastCursor > 120) { lastCursor = Date.now(); sendCursor(w); }
    if (wiring) updateRubber(w);
    if (!drag) { hoverPin(e); return; }
    if (drag.kind !== "wire") tooltip.hidden = true;
    if (drag.kind === "pan") {
      S.view.x = drag.vx + (e.clientX - drag.sx);
      S.view.y = drag.vy + (e.clientY - drag.sy);
      applyView();
    } else if (drag.kind === "move") {
      const c = S.comps.get(drag.id);
      if (!c) { drag = null; return; }
      const nx = snap(drag.ox + (w.x - drag.wx)), ny = snap(drag.oy + (w.y - drag.wy));
      if (nx !== c.x || ny !== c.y) {
        drag.moved = true;
        c.x = nx; c.y = ny;
        renderComp(c);
        renderWiresOf(c.id);
      }
    } else if (drag.kind === "wire") {
      if (Math.hypot(e.clientX - drag.sx, e.clientY - drag.sy) > 4) drag.moved = true;
      hoverPin(e);
    }
  });

  svg.addEventListener("pointerup", async (e) => {
    const d = drag;
    drag = null;
    svg.classList.remove("panning");
    if (!d) return;
    if (d.kind === "move" && d.moved) {
      const c = S.comps.get(d.id);
      if (c) {
        try { await api("PATCH", "/components/" + c.id, { x: c.x, y: c.y }); }
        catch (err) { /* resync already triggered on conflict/not found */ if (err.status !== 404) { c.x = d.ox; c.y = d.oy; renderComp(c); renderWiresOf(c.id); } }
      }
    } else if (d.kind === "wire" && wiring) {
      const target = document.elementFromPoint(e.clientX, e.clientY);
      const pt = target && pinTarget(target);
      if (pt && (pt.instance !== wiring.from.instance || pt.pin !== wiring.from.pin)) finishWire(pt);
      else if (!d.moved) { wiring.mode = "click"; CW.toast("Click empty space to add bends, then click the target pin. Esc cancels.", "", 2500); }
      else cancelWire(); // released on nothing: no wire
    }
  });

  svg.addEventListener("wheel", (e) => {
    e.preventDefault();
    const r = svg.getBoundingClientRect();
    const mx = e.clientX - r.left, my = e.clientY - r.top;
    zoomAt(mx, my, Math.exp(-e.deltaY * 0.0015));
  }, { passive: false });

  function zoomAt(mx, my, f) {
    const k = Math.min(4, Math.max(0.2, S.view.k * f));
    S.view.x = mx - ((mx - S.view.x) * k) / S.view.k;
    S.view.y = my - ((my - S.view.y) * k) / S.view.k;
    S.view.k = k;
    applyView();
  }

  function fit() {
    const r = svg.getBoundingClientRect();
    if (!S.comps.size) { S.view = { x: 40, y: 40, k: 1 }; applyView(); return; }
    let x0 = Infinity, y0 = Infinity, x1 = -Infinity, y1 = -Infinity;
    for (const c of S.comps.values()) {
      const [bw, bh] = size(typeOf(c), c.rotation || 0);
      x0 = Math.min(x0, c.x); y0 = Math.min(y0, c.y - 30); x1 = Math.max(x1, c.x + bw); y1 = Math.max(y1, c.y + bh + 20);
    }
    const pad = 60;
    const k = Math.min(1.5, Math.max(0.2, Math.min((r.width - pad * 2) / (x1 - x0 || 1), (r.height - pad * 2) / (y1 - y0 || 1))));
    S.view = { k, x: (r.width - (x1 - x0) * k) / 2 - x0 * k, y: (r.height - (y1 - y0) * k) / 2 - y0 * k };
    applyView();
  }

  function showTooltip(e, html) {
    // fixed to the window and sized to its content; flips to the other side
    // of the cursor when it would leave the window, instead of wrapping
    tooltip.innerHTML = html;
    tooltip.hidden = false;
    const w = tooltip.offsetWidth, h = tooltip.offsetHeight, m = 8;
    let x = e.clientX + 14, y = e.clientY + 14;
    if (x + w > innerWidth - m) x = e.clientX - 14 - w;
    if (y + h > innerHeight - m) y = e.clientY - 14 - h;
    tooltip.style.left = Math.max(m, x) + "px";
    tooltip.style.top = Math.max(m, y) + "px";
  }
  // Part tooltip: designator, name and pin labels per on-screen side, at any
  // rotation; never while dragging, panning or drawing a wire.
  const SIDE_NAMES = { t: "top", r: "right", b: "bottom", l: "left" };
  function hoverPart(e) {
    const g = !drag && !wiring && e.target.closest && e.target.closest(".comp");
    const c = g && S.comps.get(g.dataset.id);
    const hid = c && pinsOf.get(c.id);
    if (!hid) { tooltip.hidden = true; return; }
    let html = `<strong>${esc(c.designator)}</strong> ${esc(typeOf(c).name)}`;
    for (const s of ["t", "r", "b", "l"]) {
      const along = s === "t" || s === "b";
      const edge = hid.filter((q) => q.side === s).sort((a, b) => (along ? a.x - b.x : a.y - b.y));
      if (edge.length) html += `<br><span class="muted">${SIDE_NAMES[s]}:</span> ${edge.map((q) => esc(q.label)).join(", ")}`;
    }
    showTooltip(e, html);
  }
  function hoverPin(e) {
    const pt = pinTarget(e.target);
    if (!pt) { hoverPart(e); return; }
    const c = S.comps.get(pt.instance);
    const p = typeOf(c).pins.find((x) => x.id === pt.pin);
    if (!p) return;
    const net = S.nets.byPin.get(pt.instance + "." + pt.pin);
    showTooltip(e, `<strong>${esc(c.designator)}.${esc(p.label || p.id)}</strong> <span class="muted">${esc(p.id)}</span><br>` +
      `${esc(p.role)}${p.voltage ? " · " + p.voltage + "V" : ""}` +
      (p.caps && p.caps.length ? `<br><span class="caps">${esc(p.caps.join(", "))}</span>` : "") +
      `<br>net: ${net ? esc(net) : '<span class="muted">not connected</span>'}`);
  }
  svg.addEventListener("pointerleave", () => (tooltip.hidden = true));

  // ---------- keyboard ----------
  const hiddenView = () => body.classList.contains("view-breadboard"); // see breadboard.js
  document.addEventListener("keydown", (e) => {
    if (hiddenView() || e.target.closest("input, textarea, select, [contenteditable]") || document.querySelector("dialog[open]")) return;
    if (e.key === "Escape") { if (wiring) cancelWire(); else if (S.sel) select(null); }
    else if (e.key === "Delete" || e.key === "Backspace") { e.preventDefault(); deleteSelection(); }
    else if ((e.key === "d" || e.key === "D") && (e.ctrlKey || e.metaKey)) { e.preventDefault(); duplicateSelection(); }
    else if ((e.key === "r" || e.key === "R") && !e.ctrlKey && !e.metaKey) rotateSelection();
    else if (e.key === "+" || e.key === "=") zoomAt(svg.clientWidth / 2, svg.clientHeight / 2, 1.2);
    else if (e.key === "-") zoomAt(svg.clientWidth / 2, svg.clientHeight / 2, 1 / 1.2);
  });

  // ---------- palette drag & drop ----------
  const palette = $("#palette");
  palette.addEventListener("dragstart", (e) => {
    const it = e.target.closest(".pal-item");
    if (!it) return;
    e.dataTransfer.setData("application/x-circuit-type", it.dataset.type);
    e.dataTransfer.setData("text/plain", it.dataset.type);
    e.dataTransfer.effectAllowed = "copy";
  });
  svg.addEventListener("dragover", (e) => { e.preventDefault(); e.dataTransfer.dropEffect = "copy"; });
  svg.addEventListener("drop", (e) => {
    e.preventDefault();
    const type = e.dataTransfer.getData("application/x-circuit-type") || e.dataTransfer.getData("text/plain");
    if (type) { const w = toWorld(e); placeAt(type, w.x, w.y).catch(() => {}); }
  });
  // placeCenter drops a part at the nearest free spot to the middle of the view.
  function placeCenter(type) {
    const t = S.types.get(type);
    if (!t) return;
    const r = svg.getBoundingClientRect();
    const cx = (r.width / 2 - S.view.x) / S.view.k, cy = (r.height / 2 - S.view.y) / S.view.k;
    const boxes = [...S.comps.values()].map((c) => { const [w, h] = size(typeOf(c), c.rotation || 0); return [c.x - 30, c.y - 40, c.x + w + 30, c.y + h + 40]; });
    const free = (x, y) => boxes.every(([x0, y0, x1, y1]) => x + t.width < x0 || x > x1 || y + t.height < y0 || y > y1);
    for (let ring = 0; ring < 40; ring++) {
      for (let i = -ring; i <= ring; i++) {
        for (const [dx, dy] of [[i, -ring], [i, ring], [-ring, i], [ring, i]]) {
          const x = snap(cx - t.width / 2 + dx * 40), y = snap(cy - t.height / 2 + dy * 40);
          if (free(x, y)) { placeAt(type, x + t.width / 2, y + t.height / 2).catch(() => {}); return; }
        }
      }
    }
    placeAt(type, cx, cy).catch(() => {});
  }
  palette.addEventListener("click", (e) => { const it = e.target.closest(".pal-item"); if (it) placeCenter(it.dataset.type); });
  palette.addEventListener("keydown", (e) => { const it = e.target.closest(".pal-item"); if (it && e.key === "Enter") placeCenter(it.dataset.type); });

  // ---------- panels ----------
  function showTab(name) {
    document.querySelectorAll(".tabs [data-tab]").forEach((b) => b.setAttribute("aria-selected", String(b.dataset.tab === name)));
    document.querySelectorAll(".tabpanel").forEach((p) => (p.hidden = p.dataset.panel !== name));
  }
  document.querySelector(".tabs").addEventListener("click", (e) => { const b = e.target.closest("[data-tab]"); if (b) showTab(b.dataset.tab); });

  $("#props-panel").addEventListener("click", async (e) => {
    const b = e.target.closest("[data-action]");
    if (!b) return;
    const a = b.dataset.action;
    if (a === "rotate") rotateSelection();
    else if (a === "duplicate") duplicateSelection();
    else if (a === "delete") deleteSelection();
    else if (a === "clear-bends" && S.sel && S.sel.kind === "w") api("PATCH", "/wires/" + S.sel.id, { waypoints: [] }).catch(() => {});
  });
  document.querySelector(".stage-tools").addEventListener("click", (e) => {
    const b = e.target.closest("[data-action]");
    if (!b || hiddenView()) return;
    if (b.dataset.action === "fit") fit();
    else zoomAt(svg.clientWidth / 2, svg.clientHeight / 2, b.dataset.action === "zoom-in" ? 1.25 : 0.8);
  });
  // clicking a net member, a wiring step or a warning highlights it on the canvas
  document.querySelector(".sidebar.right").addEventListener("click", (e) => {
    const step = e.target.closest(".step[data-wire]");
    if (step && S.wires.has(step.dataset.wire)) { S.sel = { kind: "w", id: step.dataset.wire }; highlightSelection(); return; }
    const warn = e.target.closest(".warning[data-pins]");
    if (warn) {
      const keys = warn.dataset.pins.split(" ").map((ref) => {
        const [des, pin] = splitKey(ref);
        const c = [...S.comps.values()].find((x) => x.designator === des);
        return c ? c.id + "." + pin : "";
      });
      S.sel = null; highlightSelection(keys);
      return;
    }
    const hl = e.target.closest("[data-hl]");
    if (hl) { S.sel = null; highlightSelection([hl.dataset.hl]); }
  });
  body.addEventListener("htmx:afterSwap", (e) => {
    const t = e.detail.target;
    if (t && t.id === "checks-panel") {
      const box = t.querySelector("[data-warning-count]");
      const n = box ? Number(box.dataset.warningCount) : 0;
      $("#warn-count").textContent = n ? String(n) : "";
      S.warnPins = [...t.querySelectorAll(".warning[data-pins]")].flatMap((w) => w.dataset.pins.split(" ").filter(Boolean));
      drawWarnings();
    }
  });

  // ---------- workspace name, viewer name, share ----------
  $("#ws-name").addEventListener("click", async () => {
    const n = prompt("Rename workspace", S.name || $("#ws-name").textContent);
    if (n && n.trim() && n.trim() !== S.name) {
      const r = await fetch("/api/v1/workspaces/" + WS, { method: "PATCH", headers: Object.assign({ "Content-Type": "application/json" }, CW.headers()), body: JSON.stringify({ name: n.trim() }) });
      const j = await r.json().catch(() => null);
      if (!r.ok) CW.toast((j && j.error && j.error.message) || "Rename failed", "error");
      else if (j && j.operation) applyOp(j.operation, true);
    }
  });
  const meBtn = $("#me");
  meBtn.textContent = CW.name();
  meBtn.addEventListener("click", () => {
    const n = prompt("Your display name (shown to others)", CW.name());
    if (n) { meBtn.textContent = CW.setName(n); connect(true); }
  });
  $("#share").addEventListener("click", async () => {
    const link = body.dataset.share, mcp = body.dataset.mcp;
    const text = `Circuit whiteboard: ${link}\n` +
      `MCP server (Streamable HTTP): ${mcp}\n\n` +
      `Connect Claude Code once with:\n  claude mcp add --transport http circuitwb ${mcp}\n\n` +
      `Then ask, for example:\n` +
      `  "Open the circuit whiteboard ${link}, read the netlist and write ESP32 firmware for it."\n` +
      `  "In the circuit whiteboard ${link}, model a circuit with an ESP32, a DHT22 and an LED, then give me the wiring guide."`;
    const ok = await CW.copy(text);
    $("#share-text").textContent = text;
    $("#share-dialog").querySelector("p").textContent = ok ? "Copied to your clipboard. Paste it to your agent:" : "Copy this and paste it to your agent:";
    $("#share-dialog").showModal();
  });

  // ---------- presence & cursors ----------
  function renderPresence(list) {
    const box = $("#presence");
    box.replaceChildren();
    for (const p of list) {
      const a = document.createElement("span");
      a.className = "avatar " + p.kind;
      a.title = p.name + (p.kind === "agent" ? " (AI agent)" : p.id === CW.clientId ? " (you)" : "");
      a.innerHTML = `<b style="background:${esc(p.color)}">${esc((p.name || "?").slice(0, 1).toUpperCase())}</b>${esc(p.name)}${p.kind === "agent" ? " <em>agent</em>" : ""}`;
      box.appendChild(a);
    }
    for (const [id, c] of cursors) if (!list.some((p) => p.id === id)) { c.el.remove(); cursors.delete(id); }
  }
  const cursors = new Map();
  function renderCursor(u) {
    if (!u.cursor) return;
    let c = cursors.get(u.id);
    if (!c) {
      const g = el("g", { class: "remote-cursor" }, gOverlay);
      el("path", { d: "M0 0 L0 14 L4 10 L7 16 L9 15 L6 9 L11 9 Z", fill: u.color }, g);
      const t = el("text", { x: 12, y: 20, fill: u.color }, g);
      t.textContent = u.name;
      c = { el: g };
      cursors.set(u.id, c);
    }
    c.el.setAttribute("transform", `translate(${u.cursor.x} ${u.cursor.y})`);
    clearTimeout(c.timer);
    c.timer = setTimeout(() => { c.el.remove(); cursors.delete(u.id); }, 15000);
  }
  function sendCursor(w) {
    if (!es || es.readyState !== 1) return;
    fetch(`/whiteboard/${WS}/presence?client=${CW.clientId}`, {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ cursor: { x: Math.round(w.x), y: Math.round(w.y) }, selection: S.sel ? [S.sel.id] : [] }),
    }).catch(() => {});
  }

  // ---------- live stream ----------
  let es = null, retryTimer = null;
  const conn = $("#conn");
  function setConn(state, text) { conn.dataset.state = state; conn.querySelector("span").textContent = text; }
  function connect(force) {
    if (es && !force) return;
    if (es) es.close();
    clearTimeout(retryTimer);
    const url = `/whiteboard/${WS}/events?since=${S.rev}&client=${CW.clientId}&name=${encodeURIComponent(CW.name())}`;
    es = new EventSource(url);
    es.addEventListener("hello", () => setConn("live", "live"));
    es.addEventListener("op", (e) => { try { applyOp(JSON.parse(e.data), false); } catch (err) { console.error(err); } });
    es.addEventListener("revision", () => {});
    es.addEventListener("presence", (e) => renderPresence(JSON.parse(e.data)));
    es.addEventListener("cursor", (e) => renderCursor(JSON.parse(e.data)));
    es.addEventListener("resync", () => resync());
    es.addEventListener("deleted", () => { es.close(); $("#deleted-msg").hidden = false; });
    es.onerror = () => {
      setConn("down", "reconnecting…");
      if (es.readyState === EventSource.CLOSED) {
        // browser gave up (e.g. server restarted with an error): retry from our revision
        retryTimer = setTimeout(async () => {
          const r = await fetch("/api/v1/workspaces/" + WS).catch(() => null);
          if (r && r.status === 404) { $("#deleted-msg").hidden = false; return; }
          connect(true);
        }, 3000);
      }
      // otherwise EventSource reconnects by itself with Last-Event-ID
    };
  }

  // ---------- theme ----------
  // display colors depend on the light/dark variant: redraw on a change
  // (the toggle, or the system scheme while "System" is chosen)
  document.addEventListener("cw:theme", () => { if (S.types.size) renderAll(); });

  // ---------- collapsible parts panel (remembered per browser) ----------
  const paletteToggle = $("#palette-toggle");
  function setPaletteCollapsed(on) {
    $(".workbench").classList.toggle("palette-collapsed", on);
    paletteToggle.textContent = on ? "»" : "«";
    paletteToggle.title = on ? "Show parts panel" : "Hide parts panel";
    paletteToggle.setAttribute("aria-expanded", String(!on));
    try { localStorage.setItem("cw-palette-collapsed", on ? "1" : "0"); } catch (e) { /* storage blocked */ }
  }
  let paletteStored = null;
  try { paletteStored = localStorage.getItem("cw-palette-collapsed"); } catch (e) { /* storage blocked */ }
  setPaletteCollapsed(paletteStored === "1");
  paletteToggle.addEventListener("click", () => setPaletteCollapsed(!$(".workbench").classList.contains("palette-collapsed")));

  // ---------- boot ----------
  applyView();
  loadAll().then(() => { fit(); connect(); }).catch((e) => { CW.toast("Could not load workspace: " + e.message, "error"); });
  window.addEventListener("resize", () => {});
})();

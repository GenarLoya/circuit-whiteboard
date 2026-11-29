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
    g.setAttribute("transform", `translate(${c.x + bw / 2} ${c.y + bh / 2}) rotate(${rot}) translate(${-t.width / 2} ${-t.height / 2})`);
    el("rect", { class: "body", width: t.width, height: t.height, rx: 6, fill: t.color || "#334155" }, g);
    const title = el("text", { class: "title", x: t.width / 2, y: -8, "text-anchor": "middle" }, g);
    title.textContent = c.designator + " ";
    const ts = el("tspan", { class: "type" }, title);
    ts.textContent = t.name;
    const pv = mainProps.map((k) => c.props && c.props[k]).find(Boolean);
    if (pv) {
      const pt = el("text", { class: "prop", x: t.width / 2, y: t.height + 16, "text-anchor": "middle" }, g);
      pt.textContent = pv;
    }
    const wired = connectedPins();
    for (const p of t.pins) {
      const [x, y] = pinLocal(t, p);
      let lx = x + 8, ly = y + 3, anchor = "start";
      if (p.side === "r") { lx = x - 8; anchor = "end"; }
      if (p.side === "t") { lx = x; ly = y + 14; anchor = "middle"; }
      if (p.side === "b") { lx = x; ly = y - 7; anchor = "middle"; }
      if (t.height <= 40 && (p.side === "l" || p.side === "r")) { ly = y - 6; lx = p.side === "l" ? x - 4 : x + 4; anchor = p.side === "l" ? "end" : "start"; }
      let label = p.label || p.id;
      if (label.length > 14) label = label.slice(0, 13) + "…";
      const tx = el("text", { class: "pin-label", x: lx, y: ly, "text-anchor": anchor }, g);
      tx.textContent = label;
      el("circle", { class: `pin role-${p.role}${wired.has(c.id + "." + p.id) ? " connected" : ""}`, "data-pin": p.id, cx: x, cy: y, r: 4 }, g);
    }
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

  function routePoints(a, b, waypoints) {
    const pts = [[a.x, a.y]];
    if (waypoints && waypoints.length) {
      for (const p of waypoints) pts.push([p.x, p.y]);
    } else {
      const stub = 16;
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
    const pts = routePoints(pinPos(ca, w.a.pin), pinPos(cb, w.b.pin), w.waypoints);
    const d = pathD(pts);
    el("path", { class: "wire-hit", d }, g);
    el("path", { class: "wire", d, stroke: wireColor(w) }, g);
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
    gWires.replaceChildren();
    for (const c of S.comps.values()) renderComp(c);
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

  function removeEl(sel, id) {
    const e = (sel === ".comp" ? gComps : gWires).querySelector(`${sel}[data-id="${id}"]`);
    if (e) e.remove();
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
    if (!agent) r.style.fill = "var(--accent)";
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
      el("circle", { class: "warn-mark", cx: p.x, cy: p.y, r: 9 }, gOverlay);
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

  function hoverPin(e) {
    const pt = pinTarget(e.target);
    if (!pt) { tooltip.hidden = true; return; }
    const c = S.comps.get(pt.instance);
    const p = typeOf(c).pins.find((x) => x.id === pt.pin);
    if (!p) return;
    const net = S.nets.byPin.get(pt.instance + "." + pt.pin);
    tooltip.innerHTML = `<strong>${esc(c.designator)}.${esc(p.label || p.id)}</strong> <span class="muted">${esc(p.id)}</span><br>` +
      `${esc(p.role)}${p.voltage ? " · " + p.voltage + "V" : ""}` +
      (p.caps && p.caps.length ? `<br><span class="caps">${esc(p.caps.join(", "))}</span>` : "") +
      `<br>net: ${net ? esc(net) : '<span class="muted">not connected</span>'}`;
    const r = svg.getBoundingClientRect();
    tooltip.style.left = e.clientX - r.left + 14 + "px";
    tooltip.style.top = e.clientY - r.top + 14 + "px";
    tooltip.hidden = false;
  }
  svg.addEventListener("pointerleave", () => (tooltip.hidden = true));

  // ---------- keyboard ----------
  document.addEventListener("keydown", (e) => {
    if (e.target.closest("input, textarea, select, [contenteditable]") || document.querySelector("dialog[open]")) return;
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
    if (!b) return;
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

  // ---------- boot ----------
  applyView();
  loadAll().then(() => { fit(); connect(); }).catch((e) => { CW.toast("Could not load workspace: " + e.message, "error"); });
  window.addEventListener("resize", () => {});
})();

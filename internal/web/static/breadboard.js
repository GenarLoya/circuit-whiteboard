// Breadboard view: draws the physical layout (boards, parts, solid-core
// cables) to scale and edits it through the REST API. Everything that has to
// be right, such as free holes, routes and lengths, comes from the server; this
// file only draws it. One hole pitch (2.54 mm) is P units on screen.
(function () {
  "use strict";
  const CW = window.CW;
  const body = document.body;
  const WS = body.dataset.workspace;
  const API = "/api/v1/workspaces/" + WS;
  const SVGNS = "http://www.w3.org/2000/svg";
  const P = 20;
  const MM = 2.54;
  const COLORS = ["#ef4444", "#111827", "#f97316", "#facc15", "#22c55e", "#3b82f6", "#a855f7", "#f8fafc"];
  const COLOR_NAMES = { "#ef4444": "red", "#111827": "black", "#f97316": "orange", "#facc15": "yellow", "#22c55e": "green", "#3b82f6": "blue", "#a855f7": "purple", "#f8fafc": "white" };

  const $ = (s, r) => (r || document).querySelector(s);
  const svg = $("#bb-canvas");
  const viewport = $("#bb-viewport");
  const layer = (n) => $("#bb-" + n);
  const tooltip = $("#tooltip");
  const panels = { sel: $("#bb-sel"), cuts: $("#bb-cuts"), checks: $("#bb-checks") };
  const list = $("#bb-list");

  const S = {
    v: null, // GET /breadboard
    kinds: new Map(), // board kind -> template
    types: new Map(), // component type id -> definition
    holes: new Map(), // "x,y" -> {board, name, strip, x, y}
    strips: new Map(), // strip id -> holes
    pins: new Map(), // "x,y" -> {part, pin}
    ends: new Map(), // "x,y" -> {cable, end}
    sel: null, // {kind: "board"|"part"|"cable", id}
    view: { x: 0, y: 0, k: 1 },
    fitted: false,
    hot: [], // "U1.GPIO4" pins highlighted from the checks
  };

  // ---------- helpers ----------
  const el = (tag, attrs, parent, text) => {
    const e = document.createElementNS(SVGNS, tag);
    for (const k in attrs || {}) if (attrs[k] !== undefined && attrs[k] !== null) e.setAttribute(k, attrs[k]);
    if (text !== undefined) e.textContent = text;
    if (parent) parent.appendChild(e);
    return e;
  };
  const esc = (s) => String(s === undefined || s === null ? "" : s).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  const key = (x, y) => x + "," + y;
  const mm = (v) => String(Math.round(v * 10) / 10);
  const colorName = (c) => (c ? COLOR_NAMES[c.toLowerCase()] || c : "no color");
  const shown = (c) => CWSketch.displayColor(c || "#64748b", "wire");
  const active = () => body.classList.contains("view-breadboard");
  const part = (id) => S.v && S.v.placements.find((p) => p.instance === id);
  const board = (id) => S.v && S.v.boards.find((b) => b.id === id);
  const cable = (id) => S.v && S.v.cables.find((c) => c.id === id);

  function toWorld(e) { // in pitches
    const r = svg.getBoundingClientRect();
    return { x: (e.clientX - r.left - S.view.x) / S.view.k / P, y: (e.clientY - r.top - S.view.y) / S.view.k / P };
  }
  function overCanvas(e) {
    const r = svg.getBoundingClientRect();
    return e.clientX >= r.left && e.clientX <= r.right && e.clientY >= r.top && e.clientY <= r.bottom;
  }

  // ---------- server ----------
  // apply sends operations as one revision and redraws. Errors become toasts.
  async function apply(ops) {
    try {
      const r = await fetch(API + "/operations", {
        method: "POST",
        headers: Object.assign({ "Content-Type": "application/json" }, CW.headers()),
        body: JSON.stringify({ operations: ops }),
      });
      const j = await r.json().catch(() => null);
      if (!r.ok) throw new Error((j && j.error && j.error.message) || r.status + " " + r.statusText);
      for (const n of j.notices || []) CW.toast(n, "", 7000);
      if (j.operation && CW.applyOp) CW.applyOp(j.operation, true);
      await load(true);
      return j;
    } catch (e) {
      CW.toast(e.message, "error", 6000);
      await load(true);
      return null;
    }
  }

  let loading = 0;
  async function load(own) {
    const n = ++loading;
    try {
      if (!S.kinds.size) {
        const k = await fetch("/api/v1/breadboards").then((r) => r.json());
        S.kinds = new Map(k.boards.map((b) => [b.kind, b]));
      }
      const r = await fetch(API + "/breadboard");
      if (!r.ok) throw new Error(r.status + " " + r.statusText);
      const v = await r.json();
      if (n !== loading) return; // a newer request is on its way
      S.v = v;
      index();
      render();
      renderPanels(own);
      if (!S.fitted && active()) fit();
    } catch (e) {
      if (n === loading) CW.toast("Could not load the breadboard: " + e.message, "error");
    }
  }

  function index() {
    S.holes.clear(); S.strips.clear(); S.pins.clear(); S.ends.clear();
    for (const b of S.v.boards) {
      for (const h of S.kinds.get(b.kind).holes) {
        const rail = /^(top|bottom)/.test(h.strip);
        const strip = b.id + ":" + (rail && !b.splitRails ? h.strip.slice(0, -1) : h.strip);
        const o = { board: b.id, name: h.name, strip, x: b.x + h.x, y: b.y + h.y };
        S.holes.set(key(o.x, o.y), o);
        if (!S.strips.has(strip)) S.strips.set(strip, []);
        S.strips.get(strip).push(o);
      }
    }
    for (const p of S.v.placements) for (const pin of p.pins) S.pins.set(key(pin.x, pin.y), { part: p, pin });
    for (const c of S.v.cables) {
      if (!c.points.length) continue;
      const a = c.points[0], b = c.points[c.points.length - 1];
      S.ends.set(key(a.x, a.y), { cable: c, end: "a" });
      S.ends.set(key(b.x, b.y), { cable: c, end: "b" });
    }
    if (S.sel && !({ board, part, cable }[S.sel.kind](S.sel.id))) S.sel = null;
  }

  function inside(poly, x, y) {
    if (!poly || !poly.length) return false;
    let sign = 0;
    for (let i = 0; i < poly.length; i++) {
      const a = poly[i], b = poly[(i + 1) % poly.length];
      const c = (b.x - a.x) * (y - a.y) - (b.y - a.y) * (x - a.x);
      if (Math.abs(c) < 0.01) return false;
      if (sign && Math.sign(c) !== sign) return false;
      sign = Math.sign(c);
    }
    return true;
  }

  // target finds what lies under a point: a hole or the pin of an off-board part.
  function target(w) {
    const x = Math.round(w.x), y = Math.round(w.y);
    if (Math.hypot(w.x - x, w.y - y) > 0.48) return null;
    const k = key(x, y), hole = S.holes.get(k), pin = S.pins.get(k), end = S.ends.get(k);
    if (hole) {
      const cover = S.v.placements.find((p) => inside(p.body, x, y));
      return { x, y, hole, pin, end, cover, free: !pin && !end && !cover, ref: { instance: hole.board, pin: hole.name }, name: hole.board + "." + hole.name };
    }
    if (pin && pin.part.mode === "off-board") {
      return { x, y, pin, end, free: !end, ref: { instance: pin.part.instance, pin: pin.pin.pin }, name: pin.part.designator + "." + pin.pin.label };
    }
    return null;
  }
  function boardAt(w, margin) {
    margin = margin || 0;
    return S.v && S.v.boards.find((b) => {
      const t = S.kinds.get(b.kind);
      return w.x >= b.x - margin && w.x <= b.x + t.columns + 1 + margin && w.y >= b.y - 1 - margin && w.y <= b.y + t.height + 1 + margin;
    });
  }

  // ---------- drawing ----------
  function render() {
    drawBoards(); drawParts(); drawCables(); drawOverlay();
    $("#bb-empty").hidden = S.v.boards.length > 0;
  }

  function sketchRect(g, id, w, h, color) {
    const sk = CWSketch.body(id, w, h, color);
    el("path", { class: "fill", d: sk.fill, fill: sk.fillColor }, g);
    for (const d of sk.stroke) el("path", { class: "stroke", d, stroke: sk.strokeColor }, g);
  }

  function drawBoards() {
    const g = layer("boards");
    g.replaceChildren();
    for (const b of S.v.boards) {
      const t = S.kinds.get(b.kind);
      const bg = el("g", { class: "bb-board" + (S.sel && S.sel.kind === "board" && S.sel.id === b.id ? " selected" : ""), "data-id": b.id, transform: `translate(${b.x * P} ${b.y * P})` }, g);
      sketchRect(el("g", { class: "sketch", transform: `translate(0 ${-P})` }, bg), "board-" + b.id, (t.columns + 1) * P, (t.height + 2) * P, "#cbd5e1");
      const top = t.rails ? 4 : 0; // row j
      el("rect", { class: "bb-channel", x: P * 0.5, y: (top + 5) * P - 6, width: t.columns * P, height: P + 12, rx: 5 }, bg);
      if (t.rails) {
        const rail = t.holes.filter((h) => /^top-/.test(h.name));
        const x1 = rail[0].x * P - 9, x2 = rail[rail.length - 1].x * P + 9, mid = b.splitRails ? (x1 + x2) / 2 : null;
        for (const [y, sign] of [[-0.5, "minus"], [1.5, "plus"], [top + 13.5, "minus"], [top + 15.5, "plus"]]) {
          const d = mid ? `M${x1} ${y * P}H${mid - 14}M${mid + 14} ${y * P}H${x2}` : `M${x1} ${y * P}H${x2}`;
          el("path", { class: "bb-rail " + sign, d }, bg);
          el("text", { class: "bb-sign " + sign, x: x1 - 12, y: (y + (sign === "minus" ? 0.5 : -0.5)) * P + 5 }, bg, sign === "minus" ? "−" : "+");
        }
      }
      // all holes in one path: 830 separate elements would make panning slow
      el("path", { class: "bb-holes", d: t.holes.map((h) => `M${h.x * P - 3.5} ${h.y * P - 3.5}h7v7h-7z`).join("") }, bg);
      const labels = el("g", { class: "bb-fine" }, bg);
      for (let c = 1; c <= t.columns; c++) {
        if (c !== 1 && c % 5) continue;
        el("text", { x: c * P, y: (top - 1) * P + 11 }, labels, c);
        el("text", { x: c * P, y: (top + 12) * P - 4 }, labels, c);
      }
      const x2 = t.columns * P + 13;
      [..."jihgf"].forEach((r, i) => { el("text", { x: 7, y: (top + i) * P + 3 }, labels, r); el("text", { x: x2, y: (top + i) * P + 3 }, labels, r); });
      [..."edcba"].forEach((r, i) => { el("text", { x: 7, y: (top + 7 + i) * P + 3 }, labels, r); el("text", { x: x2, y: (top + 7 + i) * P + 3 }, labels, r); });
      el("text", { class: "bb-name", x: 4, y: -P - 7 }, bg, `${b.id} · ${b.kind} points`);
    }
  }

  function bodyGroup(g, id, poly, color, cls) {
    const [a, b, , d] = poly;
    const w = Math.hypot(b.x - a.x, b.y - a.y) * P, h = Math.hypot(d.x - a.x, d.y - a.y) * P;
    const ang = (Math.atan2(b.y - a.y, b.x - a.x) * 180) / Math.PI;
    const bg = el("g", { class: "sketch " + (cls || ""), transform: `translate(${a.x * P} ${a.y * P}) rotate(${ang})` }, g);
    sketchRect(bg, id, Math.round(w * 10) / 10, Math.round(h * 10) / 10, color);
    return bg;
  }

  function drawParts() {
    const g = layer("parts");
    g.replaceChildren();
    for (const p of S.v.placements) {
      const pg = el("g", { class: "bb-part" + (S.sel && S.sel.kind === "part" && S.sel.id === p.instance ? " selected" : "") + (p.toScale ? "" : " loose"), "data-id": p.instance }, g);
      if (p.mode === "rail") {
        const b = board(p.board), t = b && S.kinds.get(b.kind);
        if (!t) continue;
        const y = (b.y + (p.side === "top" ? 0.5 : t.height - 0.5)) * P;
        const label = el("text", { class: "bb-title rail", x: (b.x + t.columns + 1) * P + 8, y: y + 5 }, pg, p.designator);
        label.setAttribute("data-hit", "part");
        continue;
      }
      const c = p.body ? { x: (p.body[0].x + p.body[2].x) / 2, y: (p.body[0].y + p.body[2].y) / 2 } : p.pins[0];
      if (p.flexible) {
        const [a, b] = p.pins;
        el("path", { class: "bb-lead", d: `M${a.x * P} ${a.y * P}L${b.x * P} ${b.y * P}` }, pg);
      }
      if (p.body) {
        bodyGroup(pg, p.instance, p.body, p.color || "#64748b");
        el("polygon", { class: "hit", points: p.body.map((q) => q.x * P + "," + q.y * P).join(" ") }, pg);
      }
      el("text", { class: "bb-title", x: c.x * P, y: c.y * P + 5 }, pg, p.designator);
      const xs = p.pins.map((q) => q.x), ys = p.pins.map((q) => q.y);
      const along = Math.max(...xs) - Math.min(...xs) >= Math.max(...ys) - Math.min(...ys); // pins run along x
      const fine = el("g", { class: "bb-fine" }, pg);
      for (const pin of p.pins) {
        const hot = S.hot.includes(p.designator + "." + pin.pin);
        el("circle", { class: "bb-pin" + (pin.net ? " used" : "") + (hot ? " hot" : ""), cx: pin.x * P, cy: pin.y * P, r: hot ? 7 : 4.5 }, pg);
        if (p.flexible) continue;
        const x = pin.x * P, y = pin.y * P, short = pin.label.replace(/ \(.*/, "");
        if (along) {
          const down = c.y === pin.y || c.y > pin.y;
          el("text", { class: "bb-pinname", transform: `translate(${x + 3} ${y + (down ? 9 : -9)}) rotate(90)`, style: "text-anchor:" + (down ? "start" : "end") }, fine, short);
        } else {
          const right = c.x === pin.x || c.x > pin.x;
          el("text", { class: "bb-pinname", x: x + (right ? 9 : -9), y: y + 3, style: "text-anchor:" + (right ? "start" : "end") }, fine, short);
        }
      }
    }
  }

  // cablePath rounds the corners and lifts the cable in a small arc over the
  // cables it crosses.
  function cablePath(pts, crossings) {
    const v = pts.map((p) => ({ x: p.x * P, y: p.y * P }));
    if (v.length < 2) return "";
    let d = `M${v[0].x} ${v[0].y}`, cutIn = 0;
    for (let i = 1; i < v.length; i++) {
      const a = v[i - 1], b = v[i], len = Math.hypot(b.x - a.x, b.y - a.y);
      if (!len) continue;
      const u = { x: (b.x - a.x) / len, y: (b.y - a.y) / len };
      const n = v[i + 1], next = n ? Math.hypot(n.x - b.x, n.y - b.y) : 0;
      const r = n && next ? Math.min(9, len / 2, next / 2) : 0;
      const spots = crossings
        .map((c) => ({ x: c.x * P - a.x, y: c.y * P - a.y }))
        .filter((c) => Math.abs(c.x * u.y - c.y * u.x) < 0.5)
        .map((c) => c.x * u.x + c.y * u.y)
        .filter((t) => t > cutIn + 8 && t < len - r - 8)
        .sort((x, y) => x - y);
      let last = -99;
      for (const t of spots) {
        if (t - last < 16) continue;
        last = t;
        d += `L${a.x + u.x * (t - 7)} ${a.y + u.y * (t - 7)}A7 7 0 0 1 ${a.x + u.x * (t + 7)} ${a.y + u.y * (t + 7)}`;
      }
      d += `L${b.x - u.x * r} ${b.y - u.y * r}`;
      if (r) d += `Q${b.x} ${b.y} ${b.x + ((n.x - b.x) / next) * r} ${b.y + ((n.y - b.y) / next) * r}`;
      cutIn = r;
    }
    return d;
  }

  // numberSpot finds a place for the number on the longest segment that has one
  // clear of crossings and of other numbers.
  function numberSpot(c, taken) {
    const segs = c.points.slice(1).map((b, i) => ({ a: c.points[i], b, len: Math.hypot(b.x - c.points[i].x, b.y - c.points[i].y) })).sort((x, y) => y.len - x.len);
    const on = (s, t) => ({ x: (s.a.x + (s.b.x - s.a.x) * t) * P, y: (s.a.y + (s.b.y - s.a.y) * t) * P });
    for (const s of segs) for (const t of [0.5, 0.35, 0.65, 0.2, 0.8]) {
      const m = on(s, t);
      if (taken.every((q) => Math.hypot(q.x - m.x, q.y - m.y) > 17)) return m;
    }
    return on(segs[0], 0.5);
  }

  function drawCables() {
    const g = layer("cables");
    g.replaceChildren();
    const nums = layer("numbers");
    nums.replaceChildren();
    const taken = S.v.crossings.map((x) => ({ x: x.x * P, y: x.y * P }));
    for (const c of [...S.v.cables].sort((a, b) => a.number - b.number)) {
      if (c.points.length < 2) continue;
      const sel = S.sel && S.sel.kind === "cable" && S.sel.id === c.id;
      const cg = el("g", { class: "bb-cable" + (sel ? " selected" : "") + (c.cut ? " cut" : ""), "data-id": c.id }, g);
      const d = cablePath(c.points, S.v.crossings.filter((x) => x.cables[1] === c.number));
      el("path", { class: "halo", d }, cg);
      el("path", { class: "core", d, stroke: shown(c.color) }, cg);
      el("path", { class: "hit", d }, cg);
      for (const p of [c.points[0], c.points[c.points.length - 1]]) el("circle", { class: "bb-tip", cx: p.x * P, cy: p.y * P, r: 3 }, cg);
      const m = numberSpot(c, taken);
      taken.push(m);
      const ng = el("g", { class: "bb-number" + (sel ? " selected" : ""), "data-id": c.id, transform: `translate(${m.x} ${m.y})` }, nums);
      el("circle", { r: 7.5, stroke: shown(c.color) }, ng);
      el("text", { y: 3.6 }, ng, c.number);
    }
  }

  // selected cable: lengths and handles
  function drawOverlay() {
    const g = layer("handles");
    g.replaceChildren();
    const c = S.sel && S.sel.kind === "cable" && cable(S.sel.id);
    if (!c || c.points.length < 2) return;
    c.segments.forEach((s, i) => {
      const a = c.points[i], b = c.points[i + 1];
      const x = ((a.x + b.x) / 2) * P, y = ((a.y + b.y) / 2) * P, flat = Math.abs(a.y - b.y) < Math.abs(a.x - b.x);
      el("text", { class: "bb-mm" + (s.measured ? " measured" : ""), x: x + (flat ? 0 : 13), y: y + (flat ? -13 : 4), "text-anchor": flat ? "middle" : "start" }, g, mm(s.mm) + " mm");
      if (!c.cut) el("rect", { class: "bb-seg-handle " + (flat ? "ns" : "ew"), "data-seg": i, x: x - 5, y: y - 5, width: 10, height: 10, rx: 2 }, g);
    });
    if (!c.cut) c.points.slice(1, -1).forEach((p, i) => el("circle", { class: "bb-bend", "data-bend": i + 1, cx: p.x * P, cy: p.y * P, r: 5 }, g));
  }

  function applyView() {
    viewport.setAttribute("transform", `translate(${S.view.x} ${S.view.y}) scale(${S.view.k})`);
    svg.classList.toggle("far", S.view.k < 0.62);
  }
  function zoomAt(mx, my, f) {
    const k = Math.max(0.15, Math.min(6, S.view.k * f));
    f = k / S.view.k;
    S.view = { k, x: mx - (mx - S.view.x) * f, y: my - (my - S.view.y) * f };
    applyView();
  }
  function fit() {
    if (!S.v || !svg.clientWidth) return;
    const xs = [], ys = [];
    const add = (x, y) => { xs.push(x); ys.push(y); };
    for (const b of S.v.boards) { const t = S.kinds.get(b.kind); add(b.x - 1, b.y - 2.5); add(b.x + t.columns + 2, b.y + t.height + 2); }
    for (const p of S.v.placements) { for (const q of p.pins) add(q.x, q.y); for (const q of p.body || []) add(q.x, q.y); }
    for (const c of S.v.cables) for (const q of c.points) add(q.x, q.y);
    if (!xs.length) { add(0, 0); add(64, 20); }
    const x0 = Math.min(...xs) * P, y0 = Math.min(...ys) * P, w = Math.max(...xs) * P - x0, h = Math.max(...ys) * P - y0;
    const k = Math.min(2, Math.min((svg.clientWidth - 40) / w, (svg.clientHeight - 90) / h));
    S.view = { k, x: (svg.clientWidth - w * k) / 2 - x0 * k, y: (svg.clientHeight - h * k) / 2 - y0 * k };
    S.fitted = S.v.boards.length > 0;
    applyView();
  }

  // ---------- selection ----------
  function select(kind, id) {
    S.sel = kind ? { kind, id } : null;
    S.hot = [];
    render();
    renderPanels(true);
    if (kind) showTab("sel");
  }

  // ---------- pointer ----------
  let drag = null; // current gesture
  let ghostSeq = 0;
  const ghost = layer("ghost");
  const clearGhost = () => { ghostSeq++; ghost.replaceChildren(); };

  function center(pins) {
    const xs = pins.map((p) => p.x), ys = pins.map((p) => p.y);
    return { x: (Math.min(...xs) + Math.max(...xs)) / 2, y: (Math.min(...ys) + Math.max(...ys)) / 2 };
  }
  const turn = (p, times) => { let q = { x: p.x, y: p.y }; for (let i = 0; i < times; i++) q = { x: -q.y, y: q.x }; return q; };

  // startPart begins dragging a part; p is its placement or an unplaced entry.
  // With p.type it is a new part from the catalog.
  function startPart(e, p, placed, lead) {
    drag = { kind: "part", id: p.type ? "new" : p.instance, type: p.type, des: p.designator, rail: placed ? p.mode === "rail" : p.rail, canSeat: placed ? undefined : p.canSeat, sx: e.clientX, sy: e.clientY,
      rotation: placed ? p.rotation : 0, moved: false, placed, last: "", op: null, ok: false, flexible: placed ? p.flexible : p.leadSpan > 0 };
    if (placed && p.mode !== "rail") {
      const w = toWorld(e);
      drag.grab = { x: w.x - p.x, y: w.y - p.y };
      drag.offs = p.pins.map((q) => ({ x: q.x - p.x, y: q.y - p.y }));
      if (p.flexible && p.mode === "seated") {
        drag.span = { x: p.x2 - p.x || 0, y: p.y2 - p.y || 0 };
        drag.lead = lead;
        drag.at = { x: p.x, y: p.y, x2: p.x + drag.span.x, y2: p.y + drag.span.y };
      }
    }
    window.addEventListener("pointermove", movePart);
    window.addEventListener("pointerup", endPart);
    window.addEventListener("pointercancel", cancelDrag);
  }

  // partOp tells where the dragged part would go for a pointer position.
  function partOp(w) {
    if (drag.rail) {
      const b = boardAt(w, 1);
      if (!b || !S.kinds.get(b.kind).rails) return null;
      return { op: "place_part", id: drag.id, mode: "rail", at: b.id + (w.y - b.y < S.kinds.get(b.kind).height / 2 ? ".top" : ".bottom") };
    }
    if (drag.lead !== undefined && drag.lead !== null) {
      const at = Object.assign({}, drag.at), x = Math.round(w.x), y = Math.round(w.y);
      if (drag.lead === 0) { at.x = x; at.y = y; } else { at.x2 = x; at.y2 = y; }
      return Object.assign({ op: "place_part", id: drag.id }, at);
    }
    const g = drag.grab || { x: 0, y: 0 };
    const x = Math.round(w.x - g.x), y = Math.round(w.y - g.y);
    const op = { op: "place_part", id: drag.id, x, y, rotation: drag.rotation };
    const over = (drag.offs || [{ x: 0, y: 0 }]).some((o) => S.holes.has(key(x + o.x, y + o.y))) || !!boardAt(w);
    if (!over || drag.canSeat === false) { op.mode = "off-board"; return op; }
    if (drag.span) { op.x2 = x + drag.span.x; op.y2 = y + drag.span.y; }
    return op;
  }

  async function movePart(e) {
    if (!drag || drag.kind !== "part") return;
    if (!drag.moved && Math.hypot(e.clientX - drag.sx, e.clientY - drag.sy) < 5) return;
    drag.moved = true;
    drag.e = e;
    body.classList.add("bb-dragging");
    if (!overCanvas(e)) { drag.op = null; drag.last = ""; drag.wait = null; clearGhost(); tooltip.hidden = true; return; }
    const op = partOp(toWorld(e)), sig = JSON.stringify(op);
    showTip(e, esc(drag.des) + (drag.error ? `<div class="error-text">${esc(drag.error)}</div>` : ""));
    if (sig === drag.last) return;
    drag.last = sig;
    drag.op = op;
    drag.error = "";
    if (!op) { clearGhost(); drag.error = drag.rail ? "Drop it on a board with rails" : ""; return; }
    if (op.mode === "rail") { drawRailGhost(op); drag.wait = null; return; }
    drag.wait = preview(op, drag);
  }

  // preview asks the server which holes the part would use and draws it.
  async function preview(op, d) {
    const seq = ++ghostSeq;
    const q = new URLSearchParams();
    if (d.type) q.set("type", d.type); else q.set("component", op.id);
    for (const k of ["mode", "x", "y", "x2", "y2", "rotation"]) if (op[k] !== undefined) q.set(k, op[k]);
    const r = await fetch(API + "/breadboard/preview?" + q).catch(() => null);
    const pv = r && r.ok ? await r.json() : null;
    if (seq !== ghostSeq || !pv || drag !== d) return;
    if (!d.offs && pv.pins.length) { // first look at a new part: hold it by its middle
      d.offs = pv.pins.map((p) => ({ x: p.x - op.x, y: p.y - op.y }));
      const c = center(d.offs);
      d.grab = d.flexible ? { x: 0, y: 0 } : c;
      if (!d.flexible) { d.last = ""; movePart(d.e); return; }
    }
    d.ok = pv.ok;
    d.error = pv.ok ? "" : pv.error;
    drawGhost(pv, op.mode === "off-board");
    const lost = pv.pins.filter((p) => p.used && !p.reachable && op.mode !== "off-board");
    let tip = esc(d.des);
    if (!pv.ok) tip += `<div class="error-text">${esc(pv.error)}</div>`;
    else if (lost.length) tip += `<div class="warn-text">No free hole left for a cable at ${esc(lost.map((p) => p.label).join(", "))}</div>`;
    showTip(d.e, tip);
  }
  function drawGhost(pv, off) {
    ghost.replaceChildren();
    if (pv.body) el("polygon", { class: "bb-ghost" + (pv.ok ? "" : " bad"), points: pv.body.map((q) => q.x * P + "," + q.y * P).join(" ") }, ghost);
    for (const p of pv.pins) {
      const cls = p.problem ? "bad" : off || p.reachable ? "good" : "warn" + (p.used ? " used" : "");
      el("circle", { class: "bb-target " + cls, cx: p.x * P, cy: p.y * P, r: 7 }, ghost);
    }
  }
  function drawRailGhost(op) {
    clearGhost();
    const [id, side] = op.at.split("."), b = board(id), t = S.kinds.get(b.kind);
    const y = side === "top" ? b.y - 0.5 : b.y + t.height - 1.5;
    el("rect", { class: "bb-ghost", x: (b.x + 0.5) * P, y: y * P, width: t.columns * P, height: 2 * P, rx: 6 }, ghost);
  }

  async function endPart(e) {
    const d = drag;
    if (!d || d.kind !== "part") return;
    window.removeEventListener("pointermove", movePart);
    window.removeEventListener("pointerup", endPart);
    window.removeEventListener("pointercancel", cancelDrag);
    if (!d.moved) {
      cancelDrag();
      if (d.placed) select("part", d.id); else besideBoards(d);
      return;
    }
    if (d.wait) await d.wait; // a quick drop may be ahead of the preview
    if (d.wait) await d.wait;
    const op = d.op;
    cancelDrag();
    if (!op) return;
    if (S.sel && S.sel.kind === "cable") S.sel = null;
    const r = await apply(withNew(d, op)); // a rejected drop changes nothing
    if (r) select("part", d.type ? r.refs.new : d.id);
  }
  function cancelDrag() {
    window.removeEventListener("pointermove", movePart);
    window.removeEventListener("pointerup", endPart);
    window.removeEventListener("pointercancel", cancelDrag);
    drag = null;
    clearGhost();
    layer("rubber").replaceChildren();
    tooltip.hidden = true;
    body.classList.remove("bb-dragging");
  }
  // withNew adds a catalog part to the circuit in the same revision.
  const withNew = (p, op) => (p.type ? [{ op: "add_component", type: p.type, ref: "new" }, op] : [op]);
  // besideBoards places a part without a position: next to the boards, or on
  // the first rails if it stands for power rails.
  function besideBoards(p) {
    if (!p.rail) { apply(withNew(p, { op: "place_part", id: p.id, mode: "off-board" })); return; }
    const taken = S.v.placements.filter((q) => q.mode === "rail").map((q) => q.board + "." + q.side);
    for (const b of S.v.boards) if (S.kinds.get(b.kind).rails) for (const side of ["top", "bottom"]) {
      if (!taken.includes(b.id + "." + side)) { apply(withNew(p, { op: "place_part", id: p.id, mode: "rail", at: b.id + "." + side })); return; }
    }
    CW.toast("Add a board with power rails first", "error");
  }

  function rubber(from, w) {
    const g = layer("rubber");
    g.replaceChildren();
    const t = target(w), to = t || w;
    el("path", { class: "rubber", d: `M${from.x * P} ${from.y * P}L${to.x * P} ${to.y * P}` }, g);
    if (t && (t.x !== from.x || t.y !== from.y)) el("circle", { class: "bb-target " + (t.free ? "good" : "bad"), cx: t.x * P, cy: t.y * P, r: 7 }, g);
  }

  const orth = (pts) => pts.filter((p, i) => i === 0 || i === pts.length - 1 || !((pts[i - 1].x === p.x && p.x === pts[i + 1].x) || (pts[i - 1].y === p.y && p.y === pts[i + 1].y)))
    .filter((p, i, a) => i === 0 || p.x !== a[i - 1].x || p.y !== a[i - 1].y);
  const half = (v) => Math.round(v * 2) / 2;

  // bent returns the points of a cable while a bend or a segment is dragged.
  function bent(d, w) {
    const pts = d.pts.map((p) => ({ x: p.x, y: p.y }));
    if (d.bend) { pts[d.bend] = { x: half(w.x), y: half(w.y) }; return pts; }
    const i = d.seg, a = pts[i], b = pts[i + 1], flat = Math.abs(a.y - b.y) < Math.abs(a.x - b.x);
    const na = flat ? { x: a.x, y: half(w.y) } : { x: half(w.x), y: a.y }, nb = flat ? { x: b.x, y: half(w.y) } : { x: half(w.x), y: b.y };
    const out = pts.slice(0, i === 0 ? 1 : i).concat([na, nb], pts.slice(i + 1 === pts.length - 1 ? i + 1 : i + 2));
    return orth(out);
  }

  svg.addEventListener("pointerdown", (e) => {
    if (!S.v || drag) { if (drag && drag.kind === "wire" && e.button === 0) finishWire(toWorld(e)); return; }
    svg.focus({ preventScroll: true });
    if (document.activeElement && document.activeElement !== svg && document.activeElement.blur) document.activeElement.blur();
    if (e.button === 1) { startPan(e); return; }
    if (e.button !== 0) return;
    const w = toWorld(e), h = e.target;
    if (h.dataset.seg !== undefined || h.dataset.bend !== undefined) {
      const c = cable(S.sel.id);
      drag = { kind: "bend", id: c.id, pts: c.points, seg: h.dataset.seg === undefined ? undefined : +h.dataset.seg, bend: h.dataset.bend === undefined ? 0 : +h.dataset.bend, moved: false };
      svg.setPointerCapture(e.pointerId);
      return;
    }
    const cg = h.closest(".bb-cable, .bb-number"), pg = h.closest(".bb-part"), t = target(w);
    const p = pg && part(pg.dataset.id);
    if (p && p.flexible && p.mode === "seated" && t && t.pin && t.pin.part === p) { startPart(e, p, true, p.pins.indexOf(t.pin.pin)); return; }
    if (t && t.end) { // pick up a cable by its end
      drag = { kind: "end", id: t.end.cable.id, end: t.end.end, from: otherEnd(t.end), sx: e.clientX, sy: e.clientY, moved: false, start: t };
      svg.setPointerCapture(e.pointerId);
      return;
    }
    if (cg) { select("cable", cg.dataset.id); return; }
    if (t && t.free) {
      drag = { kind: "wire", from: t, sx: e.clientX, sy: e.clientY, moved: false };
      rubber(t, w);
      return;
    }
    if (p) { startPart(e, p, true); return; }
    const b = boardAt(w);
    if (b) {
      drag = { kind: "board", id: b.id, grab: { x: w.x - b.x, y: w.y - b.y }, sx: e.clientX, sy: e.clientY, moved: false, at: { x: b.x, y: b.y } };
      svg.setPointerCapture(e.pointerId);
      return;
    }
    startPan(e);
  });
  function otherEnd(end) { const p = end.cable.points; return end.end === "a" ? p[p.length - 1] : p[0]; }
  function startPan(e) {
    drag = { kind: "pan", sx: e.clientX, sy: e.clientY, vx: S.view.x, vy: S.view.y, moved: false };
    svg.setPointerCapture(e.pointerId);
    svg.classList.add("panning");
  }

  svg.addEventListener("pointermove", (e) => {
    if (!S.v) return;
    const w = toWorld(e), d = drag;
    if (!d) { hover(e, w); return; }
    if (d.kind === "part") return;
    if (d.sx !== undefined && !d.moved && Math.hypot(e.clientX - d.sx, e.clientY - d.sy) < 5) return;
    d.moved = true;
    if (d.kind === "pan") { S.view.x = d.vx + e.clientX - d.sx; S.view.y = d.vy + e.clientY - d.sy; applyView(); }
    else if (d.kind === "wire" || d.kind === "end") {
      rubber(d.from, w);
      const t = target(w);
      if (t) showTip(e, holeTip(t)); else tooltip.hidden = true;
    } else if (d.kind === "board") {
      const b = board(d.id), t = S.kinds.get(b.kind);
      d.at = { x: Math.round(w.x - d.grab.x), y: Math.round(w.y - d.grab.y) };
      ghost.replaceChildren();
      el("rect", { class: "bb-ghost", x: d.at.x * P, y: (d.at.y - 1) * P, width: (t.columns + 1) * P, height: (t.height + 2) * P }, ghost);
    } else if (d.kind === "bend") {
      d.now = bent(d, w);
      ghost.replaceChildren();
      el("path", { class: "rubber", d: cablePath(d.now, []) }, ghost);
      const total = d.now.reduce((s, p, i) => (i ? s + Math.hypot(p.x - d.now[i - 1].x, p.y - d.now[i - 1].y) : 0), 0);
      showTip(e, `Path ${mm(total * MM)} mm`);
    }
  });

  svg.addEventListener("pointerup", (e) => {
    const d = drag;
    if (!d || d.kind === "part") return;
    svg.classList.remove("panning");
    if (d.kind === "wire") {
      const t = target(toWorld(e));
      if (!d.moved || (t && t.x === d.from.x && t.y === d.from.y)) return; // clicked: a second click ends the cable
      finishWire(toWorld(e));
      return;
    }
    const w = toWorld(e);
    cancelDrag();
    if (d.kind === "pan") { if (!d.moved) select(null); }
    else if (d.kind === "end") {
      if (!d.moved) { select("cable", d.id); return; }
      const t = target(w);
      if (!t || (t.x === d.start.x && t.y === d.start.y)) return;
      S.sel = { kind: "cable", id: d.id };
      apply([{ op: "update_cable", id: d.id, [d.end]: t.ref }]);
    } else if (d.kind === "board") {
      const b = board(d.id);
      if (!d.moved || !b || (d.at.x === b.x && d.at.y === b.y)) { select("board", d.id); return; }
      apply([{ op: "update_board", id: d.id, x: d.at.x, y: d.at.y }]);
    } else if (d.kind === "bend" && d.now) setBends(d.id, d.now);
  });
  svg.addEventListener("pointercancel", () => { svg.classList.remove("panning"); cancelDrag(); });
  svg.addEventListener("dblclick", (e) => {
    if (e.target.dataset.bend === undefined || !S.sel) return;
    const c = cable(S.sel.id), i = +e.target.dataset.bend;
    if (c) setBends(c.id, c.points.filter((_, j) => j !== i));
  });
  function setBends(id, pts) { apply([{ op: "update_cable", id, bends: pts.slice(1, -1).map((p) => ({ x: p.x, y: p.y })) }]); }

  async function finishWire(w) {
    const from = drag.from, t = target(w);
    if (t && t.x === from.x && t.y === from.y) { cancelDrag(); return; }
    cancelDrag();
    if (!t) return;
    const known = new Set(S.v.cables.map((c) => c.id));
    if (!(await apply([{ op: "add_cable", a: from.ref, b: t.ref }]))) return;
    const c = S.v.cables.find((x) => !known.has(x.id));
    if (c) select("cable", c.id);
  }

  svg.addEventListener("wheel", (e) => {
    e.preventDefault();
    const r = svg.getBoundingClientRect();
    zoomAt(e.clientX - r.left, e.clientY - r.top, Math.exp(-e.deltaY * (e.deltaMode ? 0.05 : 0.0015)));
  }, { passive: false });

  // ---------- hover ----------
  function showTip(e, html) {
    if (!e) return;
    tooltip.innerHTML = html;
    tooltip.hidden = false;
    const w = tooltip.offsetWidth, h = tooltip.offsetHeight;
    tooltip.style.left = Math.max(8, Math.min(innerWidth - w - 8, e.clientX + 16)) + "px";
    tooltip.style.top = (e.clientY + 18 + h > innerHeight - 8 ? e.clientY - h - 12 : e.clientY + 18) + "px";
  }
  function holeTip(t) {
    const net = t.hole ? S.v.stripNets[t.hole.strip] : t.pin.pin.net;
    let s = `<strong>${esc(t.name)}</strong> ${net ? `<span class="net">${esc(net)}</span>` : '<span class="muted">no net</span>'}`;
    if (t.hole && t.pin) s += `<div>${esc(t.pin.part.designator)} · ${esc(t.pin.pin.label)}</div>`;
    else if (t.cover) s += `<div class="muted">covered by ${esc(t.cover.designator)}</div>`;
    if (t.end) s += `<div>cable ${t.end.cable.number}, ${t.end.cable.lengthMm} mm</div>`;
    return s;
  }
  let hoverKey = "";
  function hover(e, w) {
    const t = target(w), g = layer("strip"), k = t ? key(t.x, t.y) : "";
    if (k !== hoverKey) {
      hoverKey = k;
      g.replaceChildren();
      if (t && t.hole) for (const h of S.strips.get(t.hole.strip)) el("circle", { class: "bb-strip", cx: h.x * P, cy: h.y * P, r: 7 }, g);
    }
    svg.classList.toggle("can-wire", !!(t && t.free));
    if (t) { showTip(e, holeTip(t)); return; }
    const cg = e.target.closest(".bb-cable, .bb-number"), c = cg && cable(cg.dataset.id);
    if (c) { showTip(e, `<strong>Cable ${c.number}</strong> ${esc(c.from)} → ${esc(c.to)}<div>cut at ${c.lengthMm} mm${c.estimated ? " (estimated)" : ""}</div>`); return; }
    const pg = e.target.closest(".bb-part"), p = pg && part(pg.dataset.id);
    if (p) { showTip(e, `<strong>${esc(p.designator)}</strong> ${esc(p.name)}${p.toScale ? "" : '<div class="warn-text">Not to scale: this type has no footprint</div>'}`); return; }
    tooltip.hidden = true;
  }
  svg.addEventListener("pointerleave", () => { if (!drag) { tooltip.hidden = true; hoverKey = ""; layer("strip").replaceChildren(); } });

  // ---------- editing the selection ----------
  function rotateSel() {
    const p = S.sel && S.sel.kind === "part" && part(S.sel.id);
    if (!p || p.mode === "rail") return;
    const op = { op: "place_part", id: p.instance, mode: p.mode, rotation: (p.rotation + 90) % 360 };
    if (p.flexible && p.mode === "seated") {
      const d = turn({ x: (p.x2 || 0) - p.x, y: (p.y2 || 0) - p.y }, 1);
      Object.assign(op, { x: p.x, y: p.y, x2: p.x + d.x, y2: p.y + d.y });
      apply([op]);
      return;
    }
    // about the middle of the pins, so half a turn uses the same holes
    const c = center(p.pins);
    const about = (n) => { const d = turn({ x: p.x - c.x, y: p.y - c.y }, n); return { x: Math.round(c.x + d.x), y: Math.round(c.y + d.y), rotation: (p.rotation + 90 * n) % 360 }; };
    if (p.mode === "seated" && p.pins.length > 2 && twoRows(p)) Object.assign(op, about(2)); // a quarter turn would short its rows
    else Object.assign(op, about(1));
    apply([op]);
  }
  function twoRows(p) { return new Set(p.pins.map((q) => q.x)).size > 1 && new Set(p.pins.map((q) => q.y)).size > 1; }
  function removeSel() {
    if (!S.sel) return;
    const { kind, id } = S.sel;
    if (kind === "cable") apply([{ op: "remove_cable", id }]);
    else if (kind === "part") apply([{ op: "unplace_part", id }]);
    else if (kind === "board") {
      const used = S.v.placements.some((p) => p.board === id || p.pins.some((q) => (q.hole || "").startsWith(id + "."))) || S.v.cables.some((c) => c.from.startsWith(id + ".") || c.to.startsWith(id + "."));
      if (used && !confirm(`Remove ${id}? Its parts go back to the list and its cables are removed. The schematic does not change.`)) return;
      apply([{ op: "remove_board", id }]);
    }
  }

  document.addEventListener("keydown", (e) => {
    if (!active() || e.target.closest("input, textarea, select, [contenteditable]") || $("dialog[open]")) return;
    if (e.key === "Escape") { if (drag) cancelDrag(); else if (S.sel) select(null); }
    else if (e.key === "Delete" || e.key === "Backspace") { e.preventDefault(); if (!drag) removeSel(); }
    else if ((e.key === "r" || e.key === "R") && !e.ctrlKey && !e.metaKey) {
      if (drag && drag.kind === "part" && !drag.rail && drag.lead == null) {
        drag.rotation = (drag.rotation + 90) % 360;
        if (drag.grab) drag.grab = turn(drag.grab, 1);
        if (drag.offs) drag.offs = drag.offs.map((o) => turn(o, 1));
        if (drag.span) drag.span = turn(drag.span, 1);
        if (drag.e) movePart(drag.e);
      } else if (!drag) rotateSel();
    } else if (e.key === "+" || e.key === "=") zoomAt(svg.clientWidth / 2, svg.clientHeight / 2, 1.2);
    else if (e.key === "-") zoomAt(svg.clientWidth / 2, svg.clientHeight / 2, 1 / 1.2);
  });

  // ---------- left list ----------
  function renderList() {
    const u = S.v.unplaced;
    list.innerHTML = `<h4>Parts to place <span class="muted">${u.length}</span></h4>` + (u.length
      ? `<ul>${u.map((p) => `<li class="pal-item bb-item" data-id="${esc(p.instance)}" tabindex="0" title="${p.rail ? "Drag onto a pair of rails" : p.canSeat ? "Drag into the holes, or click to put it beside the boards" : "Drag beside the boards, or click"}">
          <span class="swatch" style="background:${esc(p.color || "#334155")}"></span><span class="pal-name">${esc(p.designator)} <span class="muted">${esc(p.name)}</span></span>${p.canSeat || p.rail ? "" : '<span class="tag">beside</span>'}</li>`).join("")}</ul>`
      : `<p class="muted small">${S.v.placements.length ? "Every part is placed." : "Drag parts from the catalog below."}</p>`);
    $("#bb-autowire").disabled = !S.v.placements.length;
  }
  list.addEventListener("pointerdown", (e) => {
    const it = e.target.closest(".bb-item");
    if (!it || e.button !== 0 || drag) return;
    e.preventDefault();
    const p = S.v.unplaced.find((x) => x.instance === it.dataset.id);
    if (p) startPart(e, p, false);
  });
  list.addEventListener("keydown", (e) => {
    const it = e.target.closest(".bb-item");
    if (!it || e.key !== "Enter") return;
    const p = S.v.unplaced.find((x) => x.instance === it.dataset.id);
    if (p) besideBoards({ id: p.instance, rail: p.rail });
  });
  // the catalog also adds new parts here; canvas.js handles it for the schematic
  const palette = $("#palette");
  async function catalogPart(it) {
    if (!S.types.has(it.dataset.type)) {
      const lib = await fetch("/api/v1/library").then((r) => r.json()).catch(() => null);
      if (lib) S.types = new Map(lib.components.map((t) => [t.id, t]));
    }
    const t = S.types.get(it.dataset.type);
    if (!t) { CW.toast("Could not load this part", "error"); return null; }
    const f = t.footprint;
    return { type: t.id, designator: t.name, rail: t.id === "breadboard-power-rail", canSeat: !!f && !f.offBoard, leadSpan: f && f.leads ? f.leads.min : 0 };
  }
  palette.addEventListener("pointerdown", async (e) => {
    const it = e.target.closest(".pal-item");
    if (!active() || !it || e.button !== 0 || drag || !S.v) return;
    let up = false;
    const released = () => { up = true; };
    window.addEventListener("pointerup", released, { once: true });
    const p = await catalogPart(it);
    window.removeEventListener("pointerup", released);
    if (!p || drag) return;
    if (up) besideBoards({ id: "new", type: p.type, rail: p.rail }); else startPart(e, p, false);
  });
  palette.addEventListener("dragstart", (e) => { if (active()) { e.preventDefault(); e.stopImmediatePropagation(); } }, true);
  palette.addEventListener("click", (e) => { if (active() && e.target.closest(".pal-item")) e.stopImmediatePropagation(); }, true);
  palette.addEventListener("keydown", async (e) => {
    const it = e.target.closest(".pal-item");
    if (!active() || !it || e.key !== "Enter" || !S.v) return;
    e.stopImmediatePropagation();
    const p = await catalogPart(it);
    if (p) besideBoards({ id: "new", type: p.type, rail: p.rail });
  }, true);
  $("#bb-side").addEventListener("click", async (e) => {
    const b = e.target.closest("[data-board]");
    if (b) { const first = !S.v || !S.v.boards.length; if (await apply([{ op: "add_board", kind: b.dataset.board }]) && first) fit(); return; }
    if (e.target.closest("#bb-autowire")) autoWire();
  });
  $("#bb-empty").addEventListener("click", async (e) => {
    const b = e.target.closest("[data-board]");
    if (b && (await apply([{ op: "add_board", kind: b.dataset.board }]))) fit();
  });
  async function autoWire() {
    const r = await apply([{ op: "auto_wire" }]);
    if (!r) return;
    const n = S.v.crossings.length, un = S.v.unplaced.length;
    CW.toast(`${S.v.cables.length} cables, ${n} crossing${n === 1 ? "" : "s"}${un ? `, ${un} part${un === 1 ? "" : "s"} not placed yet` : ""}`, "", 5000);
  }

  // ---------- right panels ----------
  function showTab(name) {
    document.querySelectorAll("[data-bbtab]").forEach((b) => b.setAttribute("aria-selected", String(b.dataset.bbtab === name)));
    for (const k in panels) panels[k].hidden = k !== name;
  }
  $(".bb-tabs").addEventListener("click", (e) => { const b = e.target.closest("[data-bbtab]"); if (b) showTab(b.dataset.bbtab); });

  // put replaces a panel's content but never what somebody is typing.
  function put(panel, html, own) {
    const a = document.activeElement, inside = a && panel.contains(a);
    if (!own && inside && a.type !== "checkbox" && a.value !== a.defaultValue) return;
    const k = inside && a.dataset.key, y = panel.scrollTop;
    panel.innerHTML = html;
    panel.scrollTop = y;
    if (k) { const f = panel.querySelector(`[data-key="${CSS.escape(k)}"]`); if (f) f.focus(); }
  }
  function renderPanels(own) {
    if (!S.v) return;
    renderList();
    put(panels.sel, selHTML(), own);
    put(panels.cuts, cutsHTML(), own);
    put(panels.checks, checksHTML(), own);
    $("#bb-check-count").textContent = S.v.checks.length || "";
  }

  function selHTML() {
    const s = S.sel;
    if (s && s.kind === "cable") return cableHTML(cable(s.id));
    if (s && s.kind === "part") return partHTML(part(s.id));
    if (s && s.kind === "board") return boardHTML(board(s.id));
    const t = totals();
    return `<div class="pad"><dl class="stats"><dt>Boards</dt><dd>${S.v.boards.length}</dd><dt>Parts placed</dt><dd>${S.v.placements.length} of ${S.v.placements.length + S.v.unplaced.length}</dd>
      <dt>Cables</dt><dd>${S.v.cables.length}</dd><dt>Crossings</dt><dd>${S.v.crossings.length}</dd><dt>Cable to cut</dt><dd>${t.left} mm</dd></dl>
      <p class="muted">Drag a part from the list into the holes. Drag from one free hole to another to add a cable. Select a cable to see its length and shape it.</p></div>`;
  }
  function boardHTML(b) {
    const t = S.kinds.get(b.kind);
    return `<div class="pad"><h3>${esc(b.id)} <span class="muted">${esc(b.kind)} points</span></h3>
      ${t.rails ? `<label class="check"><input type="checkbox" data-key="split" data-act="split" ${b.splitRails ? "checked" : ""}> The rails are interrupted in the middle</label>
      <p class="muted small">Common on 830-point boards. Check with a multimeter: if the left and right half of a rail are not connected, tick this.</p>` : `<p class="muted">This board has no power rails.</p>`}
      <p class="muted small">Drag the board by its edge or its center channel. Parts and cables on it move along.</p>
      <div class="row"><button class="btn danger" type="button" data-act="remove">Remove board</button></div></div>`;
  }
  function partHTML(p) {
    return `<div class="pad"><h3>${esc(p.designator)} <span class="muted">${esc(p.name)}</span></h3>
      ${p.toScale ? "" : '<p class="warn-text">Not to scale: this type has no footprint. Measure the cables that reach it.</p>'}
      <p class="muted">${{ seated: "In the holes", "off-board": "Beside the boards", rail: `Power rails: ${esc(p.board)} ${esc(p.side)}` }[p.mode] || ""}</p>
      <div class="row">${p.mode === "rail" ? "" : '<button class="btn" type="button" data-act="rotate">Rotate</button>'}
      ${p.mode === "seated" ? '<button class="btn ghost" type="button" data-act="beside">Put beside</button>' : ""}
      <button class="btn danger" type="button" data-act="remove">Take off</button></div>
      ${p.pins.length ? `<h4>Pins</h4><table class="pins"><thead><tr><th>Pin</th><th>Hole</th><th>Net</th></tr></thead><tbody>${p.pins.map((q) => `<tr><td>${esc(q.label)}</td><td>${esc(q.hole || "—")}</td><td>${q.net ? `<span class="net">${esc(q.net)}</span>` : '<span class="muted">—</span>'}</td></tr>`).join("")}</tbody></table>` : ""}</div>`;
  }
  function cableHTML(c) {
    const k = S.v.cutting, dis = c.cut ? "disabled" : "";
    return `<div class="pad"><h3>Cable ${c.number} ${c.net ? `<span class="net">${esc(c.net)}</span>` : ""}</h3><p>${esc(c.from)} → ${esc(c.to)}</p>
      <p class="bb-length">${c.lengthMm} mm${c.estimated ? ' <span class="warn-text">estimated</span>' : ""}</p>
      ${c.estimated ? '<p class="warn-text small">One end is at a part that is not to scale. Measure that segment and type it below.</p>' : ""}
      ${c.over ? `<p class="warn-text small">Passes over ${esc(c.over.join(", "))}.</p>` : ""}
      <table class="pins bb-segs"><thead><tr><th>Segment</th><th>On the board</th><th>Measured (mm)</th></tr></thead><tbody>
      ${c.segments.map((s, i) => `<tr><td>${i + 1}</td><td>${mm(s.calculatedMm)} mm</td><td><input data-key="m${i}" data-act="measure" data-i="${i}" inputmode="decimal" placeholder="${mm(s.calculatedMm)}" value="${s.measured ? s.mm : ""}" aria-label="Measured length of segment ${i + 1} in mm" ${dis}></td></tr>`).join("")}
      <tr><td colspan="2">Two stripped tips</td><td>${mm(2 * k.tipMm)}</td></tr><tr><td colspan="2">Slack</td><td>${mm(k.slackMm)}</td></tr></tbody></table>
      <label class="check"><input type="checkbox" data-key="cut" data-act="cut" ${c.cut ? "checked" : ""}> Already cut${c.cut ? ": route and length stay as they are" : ""}</label>
      <h4>Color</h4><span class="colors">${COLORS.map((x) => `<label class="color-opt" title="${COLOR_NAMES[x]}"><input type="radio" name="bb-color" data-act="color" value="${x}" aria-label="${COLOR_NAMES[x]}" ${x === (c.color || "").toLowerCase() ? "checked" : ""}><i style="background:${x}"></i></label>`).join("")}</span>
      <label>Label <input data-key="label" data-act="label" maxlength="40" value="${esc(c.label)}" placeholder="e.g. SDA"></label>
      <div class="row">${c.fixed && !c.cut ? '<button class="btn ghost" type="button" data-act="auto">Route automatically</button>' : ""}<button class="btn danger" type="button" data-act="remove">Remove</button></div>
      <p class="muted small">Drag the squares to shift a segment and the dots to move a bend. Double-click a dot to remove it.</p></div>`;
  }
  function totals() {
    let all = 0, left = 0;
    const by = new Map();
    for (const c of S.v.cables) {
      const t = by.get(c.color || "") || { all: 0, left: 0 };
      t.all += c.lengthMm; all += c.lengthMm;
      if (!c.cut) { t.left += c.lengthMm; left += c.lengthMm; }
      by.set(c.color || "", t);
    }
    return { all, left, by };
  }
  const dot = (c) => `<i class="bb-dot" style="background:${esc(c || "#64748b")}"></i>`;
  function cutsHTML() {
    const k = S.v.cutting, t = totals(), rows = [...S.v.cables].sort((a, b) => a.number - b.number);
    return `<div class="pad"><div class="row bb-settings"><label>Stripped tip (mm)<input data-key="tip" data-act="tip" inputmode="decimal" value="${k.tipMm}"></label>
      <label>Slack per cable (mm)<input data-key="slack" data-act="slack" inputmode="decimal" value="${k.slackMm}"></label></div>
      ${rows.length ? `<table class="pins bb-cuts"><thead><tr><th>#</th><th>Cut</th><th>From → to</th><th class="num">Length</th></tr></thead><tbody>
      ${rows.map((c) => `<tr data-cable="${esc(c.id)}" tabindex="0" class="${c.cut ? "done" : ""}${S.sel && S.sel.id === c.id ? " current" : ""}"><td>${dot(c.color)}${c.number}</td><td><input type="checkbox" data-act="row-cut" aria-label="Cable ${c.number} is cut" ${c.cut ? "checked" : ""}></td>
        <td>${esc(c.from)} → ${esc(c.to)}${c.label ? `<div class="muted">${esc(c.label)}</div>` : ""}</td><td class="num"><strong>${c.lengthMm}</strong> mm${c.estimated ? '<div class="warn-text">estimated</div>' : ""}</td></tr>`).join("")}</tbody></table>
      <h4>Totals</h4><table class="pins"><thead><tr><th>Color</th><th class="num">Total</th><th class="num">Still to cut</th></tr></thead><tbody>
      ${[...t.by].map(([c, x]) => `<tr><td>${dot(c)}${esc(colorName(c))}</td><td class="num">${x.all} mm</td><td class="num">${x.left} mm</td></tr>`).join("")}
      <tr><td><strong>All</strong></td><td class="num"><strong>${t.all} mm</strong></td><td class="num"><strong>${t.left} mm</strong></td></tr></tbody></table>
      <p><a class="btn small" href="${API}/cut-list?format=csv" download="cut-list.csv">Download CSV</a></p>` : '<p class="muted">No cables yet. Place the parts and use Auto-wire, or drag from one hole to another.</p>'}</div>`;
  }
  const CHECK_TITLES = { "missing-connection": "Not connected", short: "Short", unplaced: "Not placed", "unreachable-pin": "No free hole", "cable-over-part": "Over a part", "pin-without-hole": "Needs attention" };
  function checksHTML() {
    return `<div class="pad">${S.v.checks.map((c, i) => `<div class="warning ${c.kind === "unplaced" ? "mild" : ""}" data-check="${i}" tabindex="0"><strong>${esc(CHECK_TITLES[c.kind] || c.kind)}</strong><p>${esc(c.message)}</p></div>`).join("") || '<p class="ok-text">The layout matches the schematic.</p>'}
      ${S.v.crossings.length ? `<p class="muted">${S.v.crossings.length} crossing${S.v.crossings.length === 1 ? "" : "s"}: ${S.v.crossings.map((x) => `cables ${x.cables[0]} and ${x.cables[1]}`).join("; ")}.</p>` : ""}</div>`;
  }

  const number = (s) => { const n = Number(String(s).trim().replace(",", ".")); return String(s).trim() === "" || !isFinite(n) ? NaN : n; };
  document.querySelector(".sidebar.right").addEventListener("change", (e) => {
    const i = e.target, act = i.dataset.act;
    if (!act || !S.v) return;
    const c = S.sel && S.sel.kind === "cable" && cable(S.sel.id);
    const up = (o) => apply([Object.assign({ op: "update_cable", id: c.id }, o)]);
    if (act === "tip" || act === "slack") {
      const n = number(i.value);
      if (isNaN(n)) { CW.toast("Type a number in millimeters", "error"); renderPanels(true); return; }
      apply([{ op: "update_cut_settings", [act === "tip" ? "tipMm" : "slackMm"]: n }]);
    } else if (act === "row-cut") apply([{ op: "update_cable", id: i.closest("[data-cable]").dataset.cable, cut: i.checked }]);
    else if (act === "split") apply([{ op: "update_board", id: S.sel.id, splitRails: i.checked }]);
    else if (!c) return;
    else if (act === "measure") {
      const n = i.value.trim() === "" ? 0 : number(i.value);
      if (isNaN(n) || (n === 0 && i.value.trim() !== "")) { CW.toast("Type a length in millimeters, or leave it empty", "error"); renderPanels(true); return; }
      up({ measured: c.segments.map((s, j) => (j === +i.dataset.i ? n : s.measured ? s.mm : 0)) });
    } else if (act === "cut") up({ cut: i.checked });
    else if (act === "color") up({ color: i.value });
    else if (act === "label") up({ label: i.value });
  });
  document.querySelector(".sidebar.right").addEventListener("click", (e) => {
    if (!S.v) return;
    const b = e.target.closest("button[data-act]");
    if (b) {
      const act = b.dataset.act, id = S.sel && S.sel.id;
      if (act === "remove") removeSel();
      else if (act === "rotate") rotateSel();
      else if (act === "beside") apply([{ op: "place_part", id, mode: "off-board" }]);
      else if (act === "auto") apply([{ op: "update_cable", id, auto: true }]);
      return;
    }
    openRow(e);
  });
  document.querySelector(".sidebar.right").addEventListener("keydown", (e) => { if (e.key === "Enter" && e.target.matches("[data-cable], [data-check]")) openRow(e); });
  function openRow(e) {
    const row = e.target.closest("[data-cable]");
    if (row && e.target.type !== "checkbox") {
      S.sel = { kind: "cable", id: row.dataset.cable }; // stay on the list
      S.hot = [];
      render(); renderPanels(true);
      return;
    }
    const w = e.target.closest("[data-check]"), k = w && S.v.checks[+w.dataset.check];
    if (!k) return;
    const c = k.cables && S.v.cables.find((x) => x.number === k.cables[0]);
    S.sel = c ? { kind: "cable", id: c.id } : null;
    S.hot = k.pins || [];
    render(); renderPanels(true);
  }

  // ---------- views ----------
  function show(view, push) {
    const on = view === "breadboard";
    body.classList.toggle("view-breadboard", on);
    document.querySelectorAll("[data-view]").forEach((b) => b.setAttribute("aria-pressed", String((b.dataset.view === "breadboard") === on)));
    tooltip.hidden = true;
    if (push) {
      const u = new URL(location.href);
      if (on) u.searchParams.set("view", "breadboard"); else u.searchParams.delete("view");
      history.pushState(null, "", u);
    }
    if (on) load(true);
  }
  document.querySelector(".view-switch").addEventListener("click", (e) => { const b = e.target.closest("[data-view]"); if (b) show(b.dataset.view, true); });
  window.addEventListener("popstate", () => show(new URLSearchParams(location.search).get("view"), false));
  document.querySelector(".stage-tools").addEventListener("click", (e) => {
    const b = e.target.closest("[data-action]");
    if (!b || !active()) return;
    if (b.dataset.action === "fit") fit();
    else zoomAt(svg.clientWidth / 2, svg.clientHeight / 2, b.dataset.action === "zoom-in" ? 1.25 : 0.8);
  });

  // ---------- live ----------
  body.addEventListener("cw:revision", (e) => {
    if (!active() || drag) { if (drag) S.stale = true; return; }
    if (!S.v || e.detail.revision !== S.v.revision) load(false);
  });
  window.addEventListener("pointerup", () => setTimeout(() => { if (S.stale && !drag) { S.stale = false; load(false); } }, 300));
  body.addEventListener("cw:op", (e) => {
    const { op, own } = e.detail;
    if (own || !active() || !op.actor || (op.actor.kind === "human" && op.actor.name === CW.name())) return;
    if ((op.changes || []).some((c) => ["board", "placement", "cable", "cutting"].includes(c.entity))) CW.toast(`${op.actor.name} changed the breadboard`, op.actor.kind === "agent" ? "agent" : "");
  });
  document.addEventListener("cw:theme", () => { if (S.v) render(); });

  applyView();
  show(new URLSearchParams(location.search).get("view"), false);
})();

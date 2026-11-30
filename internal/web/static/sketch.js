// Hand-drawn rendering shared by the canvas and the component editor preview.
//
// Strokes come from rough.js (vendor/rough.min.js). Every shape is seeded from
// its entity id, so the same part or wire always gets the same strokes: reloads
// and unrelated edits never make it jitter. Vertices are preserved, so wire
// ends and bends stay exactly on pins. Generated paths are cached by
// id + geometry + color + theme.
//
// Colors are adjusted for display only (stored values never change): wire
// colors keep >= 3:1 against the paper, part bodies get a pastel tint of their
// type color with an outline that keeps >= 3:1, and text on a body is ink.
(function () {
  "use strict";

  const gen = window.rough ? window.rough.generator() : null;

  // ---------- theme ----------
  const PAPER = { light: "#fdfcf8", dark: "#1c1c21" };
  const INK = { light: "#1e1e1e", dark: "#ebe8e1" };
  function theme() { return window.CW && CW.theme ? CW.theme() : "light"; }

  // ---------- color math ----------
  function parse(hex) {
    let h = String(hex || "").trim().replace(/^#/, "");
    if (h.length === 3) h = h.split("").map((c) => c + c).join("");
    if (!/^[0-9a-fA-F]{6}$/.test(h)) return null;
    return [parseInt(h.slice(0, 2), 16), parseInt(h.slice(2, 4), 16), parseInt(h.slice(4, 6), 16)];
  }
  const hex = (rgb) => "#" + rgb.map((v) => Math.round(Math.max(0, Math.min(255, v))).toString(16).padStart(2, "0")).join("");
  function luminance(rgb) {
    const f = (x) => { x /= 255; return x <= 0.03928 ? x / 12.92 : Math.pow((x + 0.055) / 1.055, 2.4); };
    return 0.2126 * f(rgb[0]) + 0.7152 * f(rgb[1]) + 0.0722 * f(rgb[2]);
  }
  function contrast(a, b) {
    const x = luminance(parse(a)), y = luminance(parse(b));
    return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05);
  }
  function mix(a, b, t) { // t of a, 1-t of b
    const p = parse(a), q = parse(b);
    return hex(p.map((v, i) => v * t + q[i] * (1 - t)));
  }
  function toHsl([r, g, b]) {
    r /= 255; g /= 255; b /= 255;
    const mx = Math.max(r, g, b), mn = Math.min(r, g, b), l = (mx + mn) / 2;
    if (mx === mn) return [0, 0, l];
    const d = mx - mn, s = l > 0.5 ? d / (2 - mx - mn) : d / (mx + mn);
    let h = mx === r ? (g - b) / d + (g < b ? 6 : 0) : mx === g ? (b - r) / d + 2 : (r - g) / d + 4;
    return [h / 6, s, l];
  }
  function fromHsl([h, s, l]) {
    if (s === 0) return [l * 255, l * 255, l * 255];
    const q = l < 0.5 ? l * (1 + s) : l + s - l * s, p = 2 * l - q;
    const f = (t) => { if (t < 0) t += 1; if (t > 1) t -= 1; if (t < 1 / 6) return p + (q - p) * 6 * t; if (t < 1 / 2) return q; if (t < 2 / 3) return p + (q - p) * (2 / 3 - t) * 6; return p; };
    return [f(h + 1 / 3) * 255, f(h) * 255, f(h - 1 / 3) * 255];
  }
  // move lightness away from bg until contrast >= min (keeps hue)
  function ensureContrast(c, bg, min) {
    if (!parse(c)) return c;
    if (contrast(c, bg) >= min) return c.toLowerCase();
    const darker = luminance(parse(bg)) > 0.5;
    const hsl = toHsl(parse(c));
    for (let i = 0; i < 100; i++) {
      hsl[2] = Math.max(0, Math.min(1, hsl[2] + (darker ? -0.01 : 0.01)));
      const out = hex(fromHsl(hsl));
      if (contrast(out, bg) >= min || hsl[2] === 0 || hsl[2] === 1) return out;
    }
    return darker ? INK.light : INK.dark;
  }

  // the editor's wire palette, tuned per paper so each reads as its name
  const WIRE_MAP = {
    light: { "#facc15": "#b08900", "#f8fafc": "#868e96", "#22c55e": "#2b8a3e", "#f97316": "#d9480f" },
    dark: { "#111827": "#ced4da", "#3b82f6": "#74a7ff", "#a855f7": "#c39bff", "#ef4444": "#ff7b7b" },
  };

  // displayColor(color, kind, theme): kind is "wire", "body-fill" or "body-stroke".
  // Non-hex values (e.g. "var(--wire-signal)") pass through unchanged.
  function displayColor(color, kind, th) {
    th = th || theme();
    const c = String(color || "").toLowerCase();
    if (!parse(c)) return color;
    const paper = PAPER[th];
    if (kind === "body-fill") return mix(c, paper, th === "dark" ? 0.35 : 0.22);
    if (kind === "body-stroke") return ensureContrast(c, paper, 3);
    return ensureContrast((WIRE_MAP[th] && WIRE_MAP[th][c]) || c, paper, 3);
  }

  // ---------- seeded shapes ----------
  function seedOf(id) { // FNV-1a 32-bit -> [1, 2^31-1]
    let h = 0x811c9dc5;
    const s = String(id);
    for (let i = 0; i < s.length; i++) { h ^= s.charCodeAt(i); h = Math.imul(h, 0x01000193) >>> 0; }
    return (h % 2147483646) + 1;
  }

  const cache = new Map();
  const CACHE_MAX = 4000;
  function cached(key, make) {
    let v = cache.get(key);
    if (v) { cache.delete(key); cache.set(key, v); return v; } // LRU touch
    v = make();
    cache.set(key, v);
    if (cache.size > CACHE_MAX) cache.delete(cache.keys().next().value);
    return v;
  }
  const paths = (drawable) => gen.toPaths(drawable).map((p) => ({ d: p.d, fill: p.fill, stroke: p.stroke, strokeWidth: p.strokeWidth }));

  // body(id, w, h, typeColor, theme) -> { fill: "d", stroke: ["d", ...], fillColor, strokeColor }
  function body(id, w, h, color, th) {
    th = th || theme();
    const base = parse(color) ? color : "#64748b";
    const fillColor = displayColor(base, "body-fill", th), strokeColor = displayColor(base, "body-stroke", th);
    return cached(`b|${id}|${w}|${h}|${fillColor}|${strokeColor}`, () => {
      const seed = seedOf(id);
      const fill = paths(gen.rectangle(0, 0, w, h, { seed, roughness: 0.9, bowing: 0.6, fill: fillColor, fillStyle: "solid", stroke: "none", preserveVertices: true }));
      const stroke = paths(gen.rectangle(0, 0, w, h, { seed, roughness: 1.1, bowing: 0.8, stroke: strokeColor, strokeWidth: 1.6, preserveVertices: false }));
      return { fill: fill.filter((p) => p.fill && p.fill !== "none").map((p) => p.d).join(" "), stroke: stroke.map((p) => p.d), fillColor, strokeColor };
    });
  }

  // polyline(id, points [[x,y],...]) -> "d" with exact vertices (wire ends stay on pins)
  function polyline(id, pts) {
    const key = `w|${id}|${pts.map((p) => p[0].toFixed(1) + "," + p[1].toFixed(1)).join(";")}`;
    return cached(key, () => paths(gen.linearPath(pts, { seed: seedOf(id), roughness: 0.7, bowing: 0.7, strokeWidth: 2.2, preserveVertices: true, disableMultiStroke: true }))
      .map((p) => p.d).join(" "));
  }

  // ellipse(id, cx, cy, w, h) -> ["d", ...]: a seeded sketchy ellipse (warnings)
  function ellipse(id, cx, cy, w, h) {
    return cached(`e|${id}|${cx}|${cy}|${w}|${h}`, () => paths(gen.ellipse(cx, cy, w, h, { seed: seedOf(id + ":warn"), roughness: 1.2 })).map((p) => p.d));
  }

  window.CWSketch = { ready: !!gen, theme, seedOf, displayColor, contrast, body, polyline, ellipse, ink: (th) => INK[th || theme()], paper: (th) => PAPER[th || theme()] };
})();

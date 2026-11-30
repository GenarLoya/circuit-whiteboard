# Design

## Context

See proposal.md for the motivation and specs/ for the required behavior. Relevant current state:

- **Styling:** all styling lives in `internal/web/static/app.css`, a single dark token set on `:root`. The editor canvas is one SVG built by `canvas.js`.
  - Part bodies are `rect.body` elements filled with the component type's `color`.
  - Wires are a `path.wire` (visible) plus a `path.wire-hit` (12 px transparent hit area).
  - Pins are exact `circle.pin` elements.
  - The grid is two SVG `<pattern>`s in `editor.html`.
  - Selection and net highlight use CSS `drop-shadow` filters.
- **Colors:**
  - Built-in component types use dark colors (`#0369a1`, `#111827`, `#1e3a8a`, …), designed for dark backgrounds.
  - The wire palette is red `#ef4444`, black `#111827`, orange `#f97316`, yellow `#facc15`, green `#22c55e`, blue `#3b82f6`, purple `#a855f7` and white `#f8fafc`. Wires without a color get a role color from CSS variables.
- **Component editor preview:** the server renders it with `SymbolSVG` in `internal/web/svg.go`, using the same classes as the canvas.
- **Assets:** embedded and served under `/static/` with a content-hash version, so new CSS and JS reach browsers after a rebuild. The only vendored library is htmx.
- **Tests:** the E2E suite (Playwright, 36 checks) selects by `.comp`, `.comp .body`, `.wire-g`, `.wire-hit`, `.pin`, `[data-action]` and `#props-panel`.

## Goals / Non-Goals

**Goals:**
- One theme token system with a light and a dark set, used by every page and by the canvas.
- Sketch rendering that is deterministic per entity and cheap enough to redraw while dragging.
- Keep the DOM hooks (classes and data attributes) that the editor logic and E2E tests rely on.

**Non-Goals:**
- Freehand drawing, shapes, arrows, text boxes or any other drawing tools. The canvas stays a circuit editor.
- Changing component symbols into schematic symbols. Parts remain labeled boxes.
- Per-workspace or server-side theme settings. The choice is per browser only.
- Reproducing Excalidraw's own font, logo, toolbar or layout.

## Decisions

### D1. Sketch rendering with vendored rough.js, using `preserveVertices`
Vendor `rough.js` (MIT, about 9 KB gzipped) at `static/vendor/rough.min.js` and use its generator API (`rough.generator().rectangle/linearPath` + `toPaths`). That produces path data without touching the DOM.
- **Options:**
  - Low roughness, about 1.
  - Bowing about 1.
  - `preserveVertices: true`, so polyline vertices, and therefore wire ends at pins and bends, stay exact while the strokes between them wobble.
  - Fill style `solid`, not hachure. It reads better in dense circuits, matching the "stable sketch" choice the user made.
- **Alternative considered:** a hand-written jitter function (about 80 lines). It would mean no dependency, but it would re-implement a well-tested stroke model, double strokes and fills. Rejected for quality and time.
- **Alternative considered:** a CSS or SVG `feTurbulence` displacement filter. It's cheap, but it distorts text and pins, isn't stable across zoom levels, and is slow on large SVGs. Rejected.

### D2. Determinism: seed from the entity id, plus a cache
- **Seed:** each part and wire is drawn with `seed = fnv1a32(entityId) % 2^31 || 1`. Strokes then depend only on the entity and its geometry: an unrelated edit or a reload gives identical paths.
- **Cache:** generated paths go into a `Map` keyed by `id + geometry signature + theme`. The geometry signature is the type size and fill color for bodies, and the route points and color for wires. Redraws of unchanged entities then cost nothing, and a full re-render after a remote operation stays fast. Entries are evicted when the entity is deleted.

### D3. Layering keeps exact geometry for interaction
- **Parts:**
  - `rect.body` stays as the exact, transparent hit and selection target, so E2E and drag code keep working.
  - The sketch is drawn in a sibling `g.sketch` underneath, with `pointer-events: none`.
- **Wires:**
  - `path.wire-hit` stays exact.
  - `path.wire` becomes the rough path, still carrying the display stroke color.
- **Pins:** stay exact `circle.pin` elements drawn above the sketch. Pin labels are plain text.
- **Highlights:**
  - Selection: the part's own hand-drawn border turns the accent color and gets thicker. No extra outline is added around the part (user decision during implementation).
  - Net highlight: a thicker stroke plus a translucent accent halo. Both replace the `drop-shadow` filters, which look wrong on paper and are slow.
  - Warning marks: dashed rough ellipses.

### D4. Theme tokens and switching
- **Tokens:** `app.css` defines semantic tokens: `--paper`, `--paper-2`, `--ink`, `--ink-muted`, `--line`, `--accent`, `--danger`, `--agent`, `--grid-dot`, the wire role colors and so on.
  - The light values sit on `:root`.
  - The dark values sit under `:root[data-theme="dark"]` and under `@media (prefers-color-scheme: dark) { :root:not([data-theme="light"]) }`.
  - `color-scheme` is set to match, so native controls follow the theme.
- **Avoiding a flash of the wrong theme:** a tiny inline script at the top of `<head>` in `layout.html` reads `localStorage["cw-theme"]` (inside try/catch) and sets `data-theme` before the stylesheet paints.
- **The toggle:** a three-state control in the shared top bar (System, Light, Dark) in `common.js`. It writes `cw-theme`; choosing System removes the key and the attribute. It fires a `cw:theme` event.
- **Canvas updates:** `canvas.js` listens for `cw:theme` and for `matchMedia('(prefers-color-scheme: dark)')` changes. On either, it recomputes display colors and re-renders. The cache key includes the theme.

### D5. Display colors are computed, never stored
A shared `displayColor(hex, kind, theme)` function lives in `static/sketch.js`:
- **Wires:**
  - Known palette colors map to a per-theme table. For example, yellow becomes `#ca8a04` on light paper, black becomes `--ink` on dark paper, and white becomes the muted ink on light paper.
  - Any other color's HSL lightness is adjusted until its contrast against the paper is at least 3:1, which is enough for a 2–3 px graphical stroke.
- **Bodies:**
  - Fill is the type color mixed with the paper, about 22% type color on light paper and 35% on dark.
  - Stroke is the type color darkened (light theme) or lightened (dark theme) until it reaches 3:1.
  - Text on bodies always uses `--ink`, which reaches 4.5:1 against the tinted fill. A unit test asserts this for every built-in color.

The API, MCP and database keep the stored hex values.

### D6. Typography
- **Handwritten font:** Patrick Hand (OFL-licensed), chosen by the user for its legibility at 12–16 px over Kalam (more slanted, cramped when small) and Gaegu (rougher, weaker with digits such as "GPIO23"). It is vendored as a subset `woff2` (Latin, Latin-1 Supplement and Latin Extended-A, so Spanish accents and ñ work) with its license file in `static/fonts/`, declared with `@font-face` and `font-display: swap`.
- **Fallback stack:** `"Patrick Hand", "Comic Neue", "Segoe Print", cursive, var(--sans)`. Symbols the font lacks, such as Ω, µ and −, fall back per glyph.
- **Clean fonts:** pin labels, ids, the netlist text and `<code>` keep `--mono`. Body copy in long panel text uses `--sans`; headings, buttons, tabs, designators, part names and wire labels use `--hand`.
- **Alternatives considered:** Excalidraw's own fonts. Rejected to keep a distinct identity, even though they are OFL-licensed.

### D7. Shared sketch module and the server-rendered preview
- **`static/sketch.js`:** a new file exposing `window.CWSketch = { seedOf, body, polyline, displayColor, theme }`. It's loaded by `layout.html` after `rough.min.js`.
- **Canvas:** `canvas.js` uses it.
- **Preview:**
  - `SymbolSVG` keeps emitting exact markup, plus `data-sketch-id` and `data-color` on the body rect.
  - `common.js` runs a small enhancer on `load` and `htmx:afterSwap` that replaces preview bodies with sketched ones through the same module.
  - The preview therefore matches the canvas in both variants (whiteboard-editor › Custom component editor) and needs no Go port of the sketch algorithm.
  - The preview seed uses the type id, so it's stable while the user types.

### D8. Grid and paper
- **Paper:** the canvas background is `--paper`.
- **Grid:** the line patterns become a dot grid, a 1 px dot every 20 units and a slightly larger dot every 100. It's drawn with `--grid-dot` at low contrast and stays below all content. Snapping is unchanged.
- **Other pages:** the home page and the panels use flat paper with sketch-bordered cards, made with a CSS `border-image`-free approach: an irregular `border-radius` (e.g. `255px 15px 225px 15px / 15px 225px 15px 255px`) and a 2 px ink border. No JS is needed for HTML controls.

### D9. Performance budget
- **Targets:**
  - A full re-render of a 25-part, 42-wire workspace stays under 150 ms. It is about 100 ms today; the cache absorbs the rough.js cost.
  - Dragging redraws only the moved part and its wires: one body and a few `linearPath` calls per frame.
- **Measurement:** with the existing Playwright perf probe.
- **Result (2026-11-29):**
  - Full re-render: 92–125 ms, which passes.
  - Dragging the most-connected part: about 10 fps. This is a **known limitation**, deferred to `optimize-wire-routing-drag`. The cost is the wire auto-router (`autoRoute`/`astar`) running for every attached wire on each pointer move. rough.js adds about 10 ms.

## Risks / Trade-offs

- **Handwritten text can be hard to read at small zoom.**
  - Mitigation: use it only at 12 px and above. Pin labels and data stay in the mono font. The `ui-theme` legibility requirement and contrast tests guard it.
- **rough.js cost on large circuits.**
  - Mitigation: the D2 cache, low roughness, solid fills (no hachure), and re-rendering only the dragged entities.
- **Stroke wobble making wire ends look disconnected.**
  - Mitigation: `preserveVertices` keeps vertices exact, and pins are drawn above the strokes.
- **User-chosen custom colors with poor contrast.**
  - Mitigation: the display-only adjustment in D5. The stored colors are untouched, so nothing is lost if the theme changes later.
- **Font glyph coverage (Ω, µ, −).**
  - Mitigation: per-glyph fallback in the font stack. A task checks resistor values render correctly.
- **The E2E suite depends on DOM structure.**
  - Mitigation: D3 keeps the classes. New checks are added for the toggle, stability and offline assets.
- **Binary and asset size grow by about 100–200 KB.** Acceptable.

## Migration Plan

There is no data migration. The new assets ship in the binary, and the content-hash asset versioning forces browsers to load the new CSS and JS. Rollback means reverting the commit; nothing persistent changes. Viewers' `cw-theme` keys are harmless if the feature is reverted.

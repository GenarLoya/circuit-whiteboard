# Proposal

## Why

The current dark "blueprint" look is dense and technical. A hand-drawn, paper-like whiteboard (in the spirit of Excalidraw) feels more approachable for sketching circuits with an agent and makes screenshots easier to read and share. The app's own identity stays: this is a restyle, not a copy of Excalidraw's branding, logo or UI layout.

## What Changes

- **BREAKING (visual):** the dark blueprint theme is replaced by a hand-drawn sketch style across the whole app: whiteboard canvas, editor panels, top bar, home page, component library and component editor.
- **Light theme by default, plus a dark variant.** The page follows the operating-system preference until the viewer picks Light, Dark or System with a toggle in the top bar. The choice is remembered per browser.
- **Handwritten typography** for headings, buttons, designators, part names and wire labels. Small pin labels, ids, the netlist text and code stay in a clean, legible font.
- **Soft pastel palette:** paper background, ink-colored text, pastel fills derived from each component type's color, and accents in pastel tones.
- **Sketchy rendering of parts and wires.** Part bodies and wires are drawn with rough, hand-drawn strokes and fills that are stable per part/wire (seeded from its id), so they do not jitter when redrawn or when another participant edits.
- **Pins stay exact.** Pins, connection points, hit areas, grid snapping and wire endpoints keep exact geometry.
- **Theme-aware display of colors.** Wire palette colors (for example black or white wires) and dark component-type colors stay readable on both light and dark paper. Stored color values are unchanged.
- **Matching previews and highlights.** The component editor preview uses the same sketch style as the canvas. Selection, net highlight, agent-change highlight, warnings and presence cursors are restyled to read well on paper.
- **Self-hosted assets.** The handwritten font and the sketch-rendering library are vendored and embedded, so the app keeps working offline and makes no third-party requests.

No data, API, MCP or storage changes.

## Capabilities

### New Capabilities
- `ui-theme`: the app-wide visual theme. It covers the light and dark variants and their toggle, typography and legibility rules, the color palette and theme-aware display of user colors, the stable sketch rendering of parts and wires, and the self-hosted theme assets.

### Modified Capabilities
- `whiteboard-editor`: the "Blueprint canvas" requirement becomes a sketch-style whiteboard canvas. The component editor preview must match the sketch-style symbol drawn on the canvas.

## Impact

- **Frontend:**
  - `internal/web/static/app.css`: rewritten tokens and components, with light and dark token sets.
  - `internal/web/static/canvas.js`: sketch rendering of bodies and wires, display color mapping, highlight styles.
  - `internal/web/static/common.js`: theme toggle and preview sketching.
  - `internal/web/templates/*.html`: toggle in the top bar and an early theme script in the head.
  - `favicon.svg`.
- **Server:** `internal/web/svg.go` (preview markup hooks).
- **New vendored assets:** the rough.js library (MIT) and a handwritten web font under the SIL Open Font License, both embedded in the binary. Binary size grows by roughly 100–200 KB.
- **Tests:** the browser E2E suite needs selector and visual checks updated. The Go tests are unaffected.
- **Docs:** README screenshots and wording that mention the blueprint look.
- **Not affected:** REST API, MCP tools, the stored data model and color values, realtime protocol, deployment.

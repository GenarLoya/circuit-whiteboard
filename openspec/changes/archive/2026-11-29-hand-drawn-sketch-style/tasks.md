# Tasks

## 1. Vendored assets

- [x] 1.1 Vendor `rough.js` (pinned version, MIT license header kept) as `internal/web/static/vendor/rough.min.js`; verify `go build` embeds it and `GET /static/vendor/rough.min.js?v=…` returns 200 with a JavaScript content type
- [x] 1.2 Vendor Patrick Hand (the chosen font) as a subset `woff2` (Latin, Latin-1 Supplement, Latin Extended-A) under `internal/web/static/fonts/` with its OFL license file. Verify the file is served from `/static/fonts/`, is under 60 KB, and renders "R1 Resistor 220Ω", "añadir" and "ESP32 DevKit V1", with Ω falling back per glyph.

## 2. Theme tokens and switching

- [x] 2.1 Rewrite the token block of `app.css` into semantic light tokens on `:root` and dark tokens under `[data-theme="dark"]` and the `prefers-color-scheme: dark` media query (D4), including `color-scheme`, `@font-face` and the `--hand`, `--sans` and `--mono` stacks. Verify every page still renders with no undefined `var()` references by grepping for tokens that are used but not defined.
- [x] 2.2 Add the inline early theme script to `<head>` in `layout.html`, and the System, Light and Dark control to the shared top bar (home, editor, components and not-found pages), with logic in `common.js` (localStorage inside try/catch, `cw:theme` event). Verify in Playwright:
  - choosing Dark applies without a reload and persists to another page;
  - System follows an emulated `colorScheme`;
  - a page loaded with Dark stored never paints light (check the computed background on first paint);
  - with storage blocked the control still works.
- [x] 2.3 Restyle the shared components in `app.css`: buttons, inputs, selects, tabs, tables, cards, toasts, kbd, top bar, the home list and the component library and editor pages. Use sketch borders (irregular radius, 2 px ink), handwritten headings, buttons and tabs, and the mono font for code and ids. Verify with screenshots of home, components and component editor in both variants, and an automated contrast check (≥ 4.5:1) for body, muted, button and link text in both variants.

## 3. Sketch rendering on the canvas

- [x] 3.1 Create `static/sketch.js` (`CWSketch`): `seedOf` (FNV-1a), `displayColor` for wires and bodies per theme (D5), `body()` and `polyline()` wrappers over the rough.js generator with `preserveVertices`, and the path cache (D2). Load it in `layout.html`. Verify in Playwright via `page.evaluate`:
  - the same input gives identical path strings across two calls and a reload;
  - every built-in component color and every palette wire color meets the contrast targets in both themes.
- [x] 3.2 Update `canvas.js renderComp` to draw the sketched body under an exact transparent `rect.body` (D3), with pastel fill and ink or adjusted stroke, handwritten title and designator, and mono pin labels. Exact `circle.pin` elements stay on top. Verify the existing E2E suite still passes (drag, select, rotate, place) and that a screenshot shows sketched bodies.
- [x] 3.3 Update `renderWire` to draw the rough `path.wire` with the display color, keeping `path.wire-hit` exact and labels in the handwritten font. Verify in Playwright:
  - the first and last points of each `.wire` path equal the pin centers;
  - clicking a wire still selects it;
  - unrelated edits leave other wires' `d` attributes byte-identical.
- [x] 3.4 Replace the drop-shadow selection and net-highlight styles: a selected part highlights its own sketched border in the accent color (no outer outline), and selected nets get an accent halo. Restyle the agent flash, warning marks, presence cursors, the rubber-band wire and the tooltip for both themes. Verify with E2E checks for selection, net highlight and agent flash, plus screenshots in both variants.
- [x] 3.5 Switch the grid patterns in `editor.html` to the dot grid on paper (D8). React to `cw:theme` and system scheme changes by re-rendering with the new display colors. Verify that toggling the theme on an open whiteboard re-colors parts and wires without a reload, and that the canvas stays responsive.
- [x] 3.6 Measure the performance budget (D9) with the Playwright perf probe on the 25-part, 42-wire workspace. Verify a full re-render stays under 150 ms (measured 92–125 ms in both themes). The drag ≥ 30 fps target is **deferred** to the change `optimize-wire-routing-drag`: measured about 10 fps when dragging the ESP32, and about 97% of the time is pre-existing A* wire routing, not the sketch layer (about 248 ms per move before this change, about 280 ms after).

## 4. Component editor preview

- [x] 4.1 Add `data-sketch-id` and `data-color` to the preview body in `internal/web/svg.go`, and an enhancer in `common.js` that sketches `svg.symbol-preview` bodies on `load` and `htmx:afterSwap` through `CWSketch`. Verify:
  - the existing "live preview has 4 pins" E2E check still passes;
  - a new check that the preview body path equals the canvas body path for the same type, color and theme passes;
  - the Go tests pass.

## 5. Integration and docs

- [x] 5.1 Add an offline check to the E2E suite: block every request not addressed to the app's own origin, load home, a whiteboard and the component editor, and verify there are zero blocked requests, the handwritten font reports loaded (`document.fonts.check`), and sketched parts render.
- [x] 5.2 Run the full E2E suite in both color schemes. Verify 0 failures, then review screenshots of the "Bot" circuit and the 25-part workspace in light and dark to confirm legibility.
- [x] 5.3 Update README wording and screenshots that describe the blueprint look, and note the theme control. Update the whiteboard-editor main spec Purpose ("on a blueprint canvas" becomes "on a sketch-style whiteboard") as part of archiving. Verify that `grep -ri blueprint README.md docs/ internal/web` returns nothing user-facing.

## Workflow follow-up

- Archive the change after review, syncing the `ui-theme` and `whiteboard-editor` deltas into the main specs.

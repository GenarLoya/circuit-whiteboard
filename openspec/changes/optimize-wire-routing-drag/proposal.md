# Proposal

> **Status: pending (deferred).** This change records a known limitation found on 2026-11-29 while measuring task 3.6 of `hand-drawn-sketch-style`. Only the proposal exists; specs, design and tasks are to be written when the work is picked up.

## Why

Dragging a part with many wires is slow. On the 25-part, 42-wire perf workspace, dragging the ESP32 (about 30 attached wires) runs at **about 10 fps**. The drag handler takes about 280 ms per move, up to 1 s. The target is at least 30 fps.

A CPU profile shows about 97% of the drag time in wire auto-routing: `autoRoute` → `astar` in `internal/web/static/canvas.js`. On every `pointermove`, the handler runs a full A* route for every wire attached to the moved part. The sketch layer (rough.js) takes about 10 ms. The limitation predates `hand-drawn-sketch-style`: the build before it (commit `c51c108`, which added routing around parts) measures about 248 ms per move.

The full re-render is within budget, at 92–125 ms against 150 ms.

## What Changes

- Keep dragging a part at ≥ 30 fps on the 25-part, 42-wire workspace, including the most-connected part.
- Candidate approaches, to be decided in design:
  - **Cheap preview route during a drag:** orthogonal elbows that keep pin ends exact, with the full A* route run once on release.
  - **Throttle routing to one pass per animation frame:** coalesce `pointermove` events.
  - **Make the router cheaper:** coarser grid, a bounded search area, or caching per wire.
- Final wire routes after release stay as they are today.

## Capabilities

### New Capabilities
- None.

### Modified Capabilities
- `whiteboard-editor`: possibly a requirement that dragging stays responsive and wires show a provisional route while dragging. To be confirmed in design. If it is a pure performance fix with no visible behavior change, set `skip_specs: true`.

## Impact

- `internal/web/static/canvas.js`: the drag handler (`pointermove` and `pointerup`), `renderWiresOf`, `autoRoute` and `astar`.
- No change to the REST API, MCP or stored data.
- Measurement: Playwright perf probe (re-render timing via the `cw:theme` event, drag fps via `requestAnimationFrame` timestamps, and a CDP CPU profile).

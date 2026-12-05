# Design

## Context

`renderComp` in `internal/web/static/canvas.js` builds one `<g class="comp">` per instance and gives it `translate(center) rotate(rot) translate(-w/2, -h/2)`. Everything inside it is in the type's unrotated coordinates: the sketch body, the transparent `rect.body` hit target, the pin circles, the title (`y = -8`), the property value (`y = h + 16`) and the pin labels, which are placed from the pin's declared side.

Geometry helpers already exist and mirror `internal/circuit/layout.go`: `size(t, rot)` gives the rotated bounding box and `pinPos(c, pin)` gives each pin's rotated position. CSS selects through descendants (`.comp .title`, `.comp.selected .sketch .stroke`, `.flash .sketch .stroke`), and code finds pins with `.comp[data-id] .pin[data-pin]` and `pin.closest(".comp")`. The existing `#tooltip` element is used for pin hover.

## Goals / Non-Goals

**Goals:**
- Title and property value never rotate; geometry (body, pins, pin labels, hit areas, wire endpoints) behaves exactly as today.
- Rotation 0 renders the same positions as today.

**Non-Goals:**
- Changing pin labels: they keep rotating with the symbol, including reading upside down at 180°.
- Changing the custom-component symbol preview (`internal/web/svg.go`), which only draws rotation 0.
- Collision avoidance between text of different components, or between text and wires.

## Decisions

1. **Split each component into rotated symbol groups and an unrotated text group.** The outer `g.comp` (keeping `data-id`, `selected` and `flash` classes) gets only `translate(c.x, c.y)`. Inside it, `g.symbol` gets `translate(bw/2, bh/2) rotate(rot) translate(-w/2, -h/2)` and holds the sketch and `rect.body`; a sibling `g.labels` without transform holds the property value; a last `g.pins` with the same rotation holds the pin labels and circles, so pins stay drawn above the value as before.
   *Alternative:* keep one rotated group and counter-rotate the title and value. Rejected: their position would still follow the unrotated top/bottom, so at 90° the title would sit beside the part instead of above it.
   Because the outer group keeps its class and `data-id` and pins stay descendants of it, existing selectors keep working.

2. **Title and property value use the rotated bounding box.** Title at `(bw/2, -8)` and value at `(bw/2, bh + 16)`, both `text-anchor: middle`. At rotation 0 `bw = w` and `bh = h`, so positions are unchanged.

3. **Titles on a bottom layer, muted.** Titles live in a new `<g id="titles">` placed before `#wires` in the viewport, one `g.comp-title[data-id]` per component translated to `(c.x, c.y)`, so wires and bodies draw over them. They use the muted ink color at reduced opacity and ignore pointer events (selecting and dragging use the body). Component removal and full re-render also clear this layer.

4. **Part tooltip on every component.** `renderComp` records each pin's label, on-screen side (declared side rotated clockwise by `rot`: 90° maps `l→t`, `t→r`, `r→b`, `b→l`) and rotated position. Hovering a component's body (not a pin) shows the existing `#tooltip` with designator, name and the pin labels per side (top, right, bottom, left; left to right or top to bottom). Starting a move or pan hides it, and it is not shown while a drag or wiring is in progress; a pin under the pointer shows the pin tooltip instead.

5. **No server-side or data change.** Rotation is still stored and validated as today; the change is display-only, so no migration and no API or MCP change.

## Risks / Trade-offs

- [Pin labels still read upside down at 180° and vertically at 90°/270°] → Accepted by the user; the part tooltip lists them horizontally, and each pin keeps its own tooltip.
- [On a thin part turned upright, the wire leaving the top pin crosses the centered title, and the bottom wire crosses the value] → Accepted: the user chose to keep title above and value below; titles sit under wires and are muted so the wire stays readable.
- [Titles no longer start a drag or selection when clicked] → Users select and drag by the body, as with every other part of the symbol.
- [Code that reads the component group's transform or `getBBox()` expecting the old structure] → Only the agent-activity flash uses `getBBox()`, and only for wires; component tags use `c.x/c.y`.

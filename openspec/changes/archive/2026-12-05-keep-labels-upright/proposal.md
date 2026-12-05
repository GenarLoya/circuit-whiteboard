# Proposal

## Why

A component is drawn as one SVG group that is rotated as a whole, so its designator, name, main property value and pin labels rotate with the symbol. At 180° all of that text is upside down, and at 90° and 270° it runs vertically. Users often have to turn a part to the opposite side to wire it neatly, and then they can no longer read which part is which or its value; pin names can still be checked in a tooltip.

## What Changes

- On the whiteboard canvas, a component's designator, type name and main property value are always drawn horizontally and upright, whatever the component's rotation. The symbol body, pins and pin labels keep rotating together as today.
- The title stays centered above the component's rotated bounding box and the property value stays centered below it, so they keep their place relative to the part as it appears on screen.
- Hovering any part shows a tooltip with its designator, name and pin labels by side, except while dragging.
- Titles (designator and name) are drawn in a muted color beneath wires and parts.
- No change to stored data, the REST API, the MCP tools, the netlist, wire routing or the custom-component symbol preview (which is always drawn at rotation 0).

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `whiteboard-editor`: adds requirements that component titles and values stay upright at every rotation, that titles are muted and drawn beneath wires, and that hovering a part shows a tooltip with its pins.

## Impact

- `internal/web/static/canvas.js`: `renderComp` keeps the body, pins and pin labels rotated, and draws the title (on a new bottom layer) and the property value unrotated; a part tooltip lists the pins by side.
- `internal/web/templates/editor.html`: a `#titles` layer beneath `#wires`.
- `internal/web/static/app.css`: muted style for the title layer.
- No backend, schema or API changes; existing workspaces render with readable labels without migration.

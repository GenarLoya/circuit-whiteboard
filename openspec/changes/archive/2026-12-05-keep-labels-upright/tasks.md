# Tasks

## 1. Upright title and value

- [x] 1.1 In `renderComp` (`internal/web/static/canvas.js`), give the outer `g.comp` only `translate(c.x, c.y)`, put the sketch and `rect.body` in a rotated `g.symbol`, the property value in an unrotated `g.labels`, and the pin labels and circles in a rotated `g.pins` drawn last (design decision 1); verify in the browser that at rotation 0 a resistor, an LED and an ESP32 look as on `master`, and that selecting, dragging, rotating with R, flashing on a remote edit and drawing a wire from a pin still work
- [x] 1.2 Position the title at `(bw/2, -8)` and the property value at `(bw/2, bh + 16)` from the rotated bounding box (design decision 2); verify by rotating `R1` through 90°, 180° and 270° that the designator, name and resistance stay horizontal and centered above and below the part, while pin labels rotate with the part and all of an ESP32's pin labels are drawn at 90°

## 2. Subdued titles

- [x] 2.1 Move titles to a muted `#titles` layer beneath `#wires` in `editor.html` and `canvas.js`, styled in `app.css` (design decision 3); verify that a wire crossing a vertical resistor's title is drawn over it, titles look lighter than pin labels, and deleting or re-rendering parts leaves no orphan titles

## 3. Part tooltip

- [x] 3.1 Record each pin's label, on-screen side and position in `renderComp`, and show the part tooltip on hovering any component body at any rotation, hiding it while dragging, panning or wiring (design decision 4); verify by hovering an unrotated resistor (left `1`, right `2`), a rotated ESP32 (top and bottom lists), a pin (pin tooltip), and by dragging a part (tooltip hidden during the drag)

## 4. Integration check

- [x] 4.1 Open a workspace with rotated parts created by the `master` build and verify it renders as above with no data change, and that `go vet ./...` and `go test ./...` pass

## Workflow follow-up

- Review the change, then archive with `openspec archive keep-labels-upright` so the new `whiteboard-editor` requirements are merged into `openspec/specs/`.

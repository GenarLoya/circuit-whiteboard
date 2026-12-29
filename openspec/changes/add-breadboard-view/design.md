# Design

## Context

See proposal.md for motivation. What shapes the approach:

- The schematic grid is 20 units and header pins sit 20 apart, but bodies are not to scale: the Nano's pin rows are 8 grid steps apart, against 6 pitches (15.24 mm) in reality. Lengths cannot be derived from the schematic.
- Schematic wires join pins one to one. A physical strip has only five holes, and seated parts may already be joined by a strip, so wires and cables do not map one to one.
- Edits go through `workspace.Op` → `applier` → snapshot + `model.Change`, giving atomic batches, revisions and SSE broadcast.
- The schematic router lives only in `canvas.js`, routes greedily in wire order and has no cost for crossings. There is no JavaScript test setup; Go code is well tested.

## Goals / Non-Goals

**Goals:**
- One source of truth for lengths, shared by UI, REST and MCP.
- Deterministic routes: the same layout always gives the same lengths.

**Non-Goals:**
- Automatic placement of parts on the board.
- Rotated boards, perfboard, PCB or 3D views.
- Editing footprints in the component form; JSON import and the API cover it.
- Changing schematic routing or its drag performance.

## Decisions

### 1. Separate physical layout, linked to the schematic
Placements reference schematic instances but keep their own position. Alternative: apply a scale to the schematic. Rejected because it would give precise but wrong numbers.

### 2. Geometry, routing and lengths in Go
A new pure package, `internal/breadboard`, takes a snapshot and component types and returns the derived layout. The browser only draws it. Alternative: extend the JavaScript router. Rejected because the API and MCP need the same lengths, and two implementations would drift.

### 3. One lattice for everything
Positions are integers in hole pitches, in one plane shared by all boards. Holes are found from positions, so a part can span two boards. Board templates, by row offset:

    y = 0, 1        top rails
    y = 4..8        rows j..f
    y = 9, 10       center channel
    y = 11..15      rows e..a
    y = 18, 19      bottom rails

This matches photos of the user's 830-point board: 3 pitches from `e` to `f` and from the terminal rows to the nearest rail, with rail holes from row 3 to 61. Polarity on that board is `y = 0` −, `1` +, `18` −, `19` +. It has continuous rail markings, so split rails default to off. Continuity should still be tested with a meter.

Rail holes come in groups of five: 50 per rail on the 830 board, 25 on the 400 board. The 170 board has only the terminal rows. Moving a board moves the parts and cable ends on it in the same operation.

### 4. Stored and derived data
Migration `00002` adds:

| Table | Main fields |
|---|---|
| `boards` | id, kind, x, y, split_rails |
| `placements` | instance_id, mode (`seated`, `off-board`, `rail`), x, y, rotation, second lead position, board and side for rails |
| `cables` | id, number, ends A and B, color, label, bends, measured distances, origin (`auto`, `user`), cut length when cut |

`workspaces` gains `tip_mm`, `slack_mm` and `next_cable_number`. Automatic routes, lengths, checks and the cut list are derived and cached per workspace revision. A cable end is a lattice point or an off-board instance and pin.

New operations: `add_board`, `update_board`, `remove_board`, `place_part`, `unplace_part`, `add_cable`, `update_cable`, `remove_cable`, `auto_wire`, `update_cut_settings`. Any user edit to an auto cable changes its origin to `user`.

### 5. Auto-wire works on nets
For each net, collect the strips and off-board pins it touches and join them with a minimum spanning tree by hole distance, limited by the free holes in each strip. Power and ground nets touching three or more strips use a free rail of matching polarity. Alternative: one cable per schematic wire. Rejected because it runs out of holes on shared pins and adds cables where a strip already connects.

Moving a part does not silently redo cables. The checks show what broke, and the user runs auto-wire again. This keeps edits predictable.

### 6. Router
A* over a half-pitch lattice (1.27 mm), wide enough for insulated Ethernet strands of about 1 mm side by side. Costs, in pitches:

| Item | Cost |
|---|---|
| Length | 1 per pitch |
| Bend | 1 |
| Crossing | 25 |
| Sharing a line with another cable | not allowed |
| Part body | not allowed; high-cost retry if there is no route |

25 pitches is 63.5 mm, which leaves room for extra bends above the 50 mm in the spec. Cables are routed shortest first, ties by number. Then each automatic cable is removed and rerouted, keeping the result only if total cost falls, until a pass brings no improvement or 8 passes have run. Total cost only decreases, so this cannot oscillate. Fixed and cut cables are routed first and never move.

Alternative: optimal routing of all cables together. Rejected as far too costly for the benefit.

### 7. Lengths
Segments are summed exactly, then tips and slack are added and the result is rounded up once. Rounded corners are visual only and ignoring them errs on the long side, which can be trimmed. A typed distance fixes the cable's bends and is stored by segment. Marking a cable as cut stores its route and length.

### 8. A separate front-end file
`breadboard.js` renders `GET /breadboard` into its own SVG layers and refetches on the existing `cw:revision` event. While dragging, it shows only the part and target holes; routes come from the server after the drop. `?view=breadboard` selects the view. Alternative: grow `canvas.js`, already over 1,000 lines with different geometry.

### 9. No cables under parts
An ESP32 DevKitC has rows 10 pitches apart (25.40 mm in Espressif's drawing) and an 830-point board has 11 from `a` to `j`, so only one pin row keeps an uncovered hole. Moving the module one column switches which row that is. The user finds running cables under the module too difficult, so covered holes are blocked and unreachable pins are shown while placing the part. The user's board is a 26 mm wide Keyestudio core board; measured in photos against its own pin pitch, its rows are 9 pitches apart, so in columns `b` and `i` both rows keep a hole. The user should confirm this on the board. For wider boards the remedies are to shift the module, use pins on the reachable side in the schematic, or seat it across two boards. Alternative: allow cables underneath as a last choice. Rejected by the user.

### 10. Footprints are optional
Types without one stay valid and can only go off-board, using their symbol geometry and marked as not to scale. The component form does not edit footprints but must carry them through on save.

## Risks / Trade-offs

- [Rail spacing and board gaps differ between brands] → Default slack covers small differences; typed distances cover the rest. Document it.
- [Two separate boards are rarely a whole number of pitches apart] → Cables between them should use a typed distance; the guide says so.
- [Module clones differ: ESP32 DevKit boards exist with different row spacing] → Record the measured variant in the type's `source`; users with another can import a custom type.
- [Local improvement may leave an avoidable crossing] → The user can fix bends; the crossing count makes it visible.
- [Rerouting changes lengths after some cables are cut] → The cut mark freezes them.
- [Routing large layouts is slow] → Cache per revision; target under 300 ms for 100 cables on two 830 boards, checked by a benchmark.
- [Multi-strand Ethernet patch cable does not plug in well] → The guide says to use solid core, about 22–24 AWG.

## Migration Plan

1. Migration `00002` only adds tables and columns with defaults; existing workspaces open with an empty layout.
2. Each task group can ship by itself: the view stays hidden until group 6.
3. Rollback: the down migration drops the new tables and columns. Breadboard layouts are lost, schematics are not. Operation history may keep layout changes, which older versions ignore.

# Proposal

## Why

Builders who replace Dupont jumpers with solid-core wire (for example, strands from an Ethernet cable) get much tidier projects, but each wire must be cut to its exact length first. The whiteboard cannot help today: it is a schematic with symbols that are not to scale, it has no breadboard holes, and its wires cross each other freely.

## What Changes

- Add a **breadboard view** of a workspace, next to the schematic, drawn to real scale (2.54 mm per hole). Users add boards, seat the schematic's parts in holes, or leave parts such as motors off the board.
- Add **cables**: physical solid-core wires between holes or off-board pins. They are separate from schematic wires, because one electrical net may need a different set of physical wires.
- Add **auto-wire**, which proposes the cables needed to realize the schematic, and **checks** that report missing connections and unintended ones.
- Route cables flat with right-angle bends, around parts, and crossing another cable only when avoiding it would need a long detour or is impossible.
- Show each cable's **cut length**: path, stripped tips and slack. Users can type a measured distance for any segment.
- Add a **cut list** with every cable's color, ends and length, plus totals per color, exportable as CSV. A cable can be marked as cut, which freezes its route and length.
- Add physical footprints to component types.
- Expose the layout and the cut list through the REST API and MCP.

Existing workspaces and the schematic view keep working as they do today.

## Capabilities

### New Capabilities
- `breadboard-layout`: boards, part seating, cables, auto-wire, cable routing and checks against the schematic.
- `cable-cutting`: cut-length calculation, manual distances, cut state and the cut list.

### Modified Capabilities
- `whiteboard-editor`: adds the breadboard view and its editing interactions.
- `component-library`: component types may define a physical footprint.
- `circuit-workspace`: revisioned operations also cover boards, seating, cables and cutting settings.
- `circuit-api`: adds breadboard layout and cut list endpoints.
- `agent-mcp-server`: adds tools to read the layout and the cut list.

## Impact

- New Go package `internal/breadboard` for geometry, connectivity, routing and lengths.
- `internal/model`, `internal/workspace` and a second database migration for the stored layout.
- `internal/library`: optional footprint field and data for built-in parts.
- `internal/api`, `internal/mcpserver`, `docs/api.md`, `docs/mcp.md`, `README.md`.
- `internal/web`: a new `breadboard.js`, view switch, side panel and styles. The schematic router in `canvas.js` is not changed, so the pending `optimize-wire-routing-drag` change is unaffected.
- No new dependencies.

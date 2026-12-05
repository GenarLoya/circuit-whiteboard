# whiteboard-editor Specification

## Purpose

Defines the browser whiteboard where a human builds, inspects and shares circuits on a sketch-style whiteboard and watches agent edits arrive live.

## Requirements

### Requirement: Workspace home
The web UI SHALL show a home page listing workspaces with name, revision and last update, with actions to create, open and delete a workspace.

#### Scenario: Create from home
- **WHEN** a user enters a name and clicks "New workspace"
- **THEN** the browser navigates to the new workspace's share link

### Requirement: Editor URL
The whiteboard editor for a workspace SHALL be served at `http://<domain>/whiteboard/<workspace-uuid>`, which is also the workspace's share link.

#### Scenario: Open editor by URL
- **WHEN** a user opens `http://localhost:8080/whiteboard/3f2b9c1e-8d4a-4c7e-9b1a-6e5d2f0a7c44` for an existing workspace
- **THEN** the browser shows the whiteboard editor for that workspace

### Requirement: Whiteboard canvas
The workspace page SHALL render the circuit on a paper-style whiteboard canvas with a subtle grid that supports panning and zooming, in the app's sketch style. Each component SHALL be drawn with its symbol, designator, name and labeled pins; each wire SHALL be drawn between its pins following its waypoints and color.

#### Scenario: Zoom and pan
- **WHEN** a user scrolls the mouse wheel over the canvas and drags the empty background
- **THEN** the view zooms around the cursor and pans, without changing the circuit

#### Scenario: Pin labels
- **WHEN** a user hovers a pin
- **THEN** a tooltip shows the pin label, role, capabilities and the net it belongs to

#### Scenario: Grid on paper
- **WHEN** a user opens a whiteboard in either theme variant
- **THEN** the canvas shows a paper background with a faint grid that parts snap to, and the grid never hides parts, wires or labels

### Requirement: Automatic wire routing
A wire without waypoints SHALL be drawn with horizontal and vertical segments that leave each pin outward, go around the bodies of all components rather than under them, and run beside other wires rather than on top of them. When no such route exists the wire SHALL still be drawn. Routing SHALL affect display only, never the stored wire or the netlist.

#### Scenario: Wire routed around a part
- **WHEN** a wire without waypoints connects `U1.SDA` to `DS1.SDA` and the straight path between them crosses `U1`'s body
- **THEN** the wire is drawn around `U1` with right-angle bends and no segment passes over any component body

#### Scenario: Parallel wires stay visible
- **WHEN** two wires without waypoints, `SDA` and `SCL`, would follow the same path
- **THEN** they are drawn side by side on separate lanes so both remain visible

#### Scenario: Manual waypoints win
- **WHEN** a wire has waypoints
- **THEN** it is drawn through its waypoints exactly as stored, without automatic routing

### Requirement: Component palette
The workspace page SHALL show the component library grouped by category with a search box. Dragging an entry onto the canvas, or clicking it, SHALL place a new instance.

#### Scenario: Drag to place
- **WHEN** a user drags "LED" from the palette onto the canvas
- **THEN** a new LED instance is placed at the drop point, snapped to the grid

### Requirement: Editing components
Users SHALL be able to select, move (snapping to the grid), rotate in 90° steps, duplicate and delete components, and edit their designator and properties in a property panel. Components SHALL be moved only by dragging on the canvas and rotated only with the Rotate button or the R key; the property panel SHALL NOT show position or rotation fields.

#### Scenario: Move
- **WHEN** a user drags `R1` to a new location and releases
- **THEN** `R1` and its attached wire ends move, and one move operation is saved

#### Scenario: Edit property
- **WHEN** a user changes `R1`'s resistance to "1kΩ" in the property panel
- **THEN** the value is saved and the symbol label updates

#### Scenario: Property panel fields
- **WHEN** a user selects `R1`
- **THEN** the property panel shows the designator and `R1`'s properties with Apply, Rotate, Duplicate and Delete buttons, and no X, Y or rotation inputs

#### Scenario: Rotate button
- **WHEN** a user selects `R1` and clicks Rotate
- **THEN** `R1` rotates 90° clockwise and one update operation is saved

#### Scenario: Delete key
- **WHEN** a user selects `D1` and presses Delete
- **THEN** `D1` and its wires are removed

### Requirement: Drawing wires
Users SHALL create a wire by dragging from one pin to another, optionally clicking on empty canvas to add waypoints. Users SHALL be able to select a wire to change its color or label, or delete it.

#### Scenario: Draw a wire
- **WHEN** a user drags from `U1.GPIO4` and releases on `R1.1`
- **THEN** a wire between those pins is created and drawn

#### Scenario: Release on nothing
- **WHEN** a user drags from a pin and releases on empty canvas without a waypoint mode
- **THEN** no wire is created

#### Scenario: Net highlight
- **WHEN** a user selects a wire
- **THEN** every pin and wire on the same net is highlighted

### Requirement: Live updates and presence in the UI
The workspace page SHALL apply changes from other participants as they arrive, briefly highlight entities changed by others with the actor's name, and show a presence list distinguishing humans from agents.

#### Scenario: Agent change highlight
- **WHEN** an agent adds a wire
- **THEN** the wire appears and is highlighted with a label such as "added by claude" for a few seconds

#### Scenario: Connection lost
- **WHEN** the event stream disconnects
- **THEN** the page shows a "reconnecting" indicator and resumes from the last revision when the connection returns

### Requirement: Share link and agent handoff
The workspace page SHALL show a copy-to-clipboard share link and a copyable snippet explaining how to connect an MCP-capable agent to the server and which workspace link to give it.

#### Scenario: Copy link
- **WHEN** a user clicks "Share with agent"
- **THEN** the share link and the MCP server URL are copied together with a short instruction text

### Requirement: Side panels
The workspace page SHALL provide panels showing the netlist, the wiring guide and the electrical-check warnings, refreshed after every revision.

#### Scenario: Warning shown
- **WHEN** a change creates a short-circuit warning
- **THEN** the warnings panel shows it and the affected net is marked on the canvas

### Requirement: Custom component editor
The UI SHALL provide a form to create and edit a custom component type: name, category, designator prefix, size, properties and a pin table (id, label, side, offset, role, capabilities, voltage), with a live symbol preview and JSON import/export. The preview SHALL be drawn in the same sketch style and theme variant as the symbol on the canvas.

#### Scenario: Create in UI
- **WHEN** a user fills the form for a 4-pin sensor and saves
- **THEN** the component appears in the palette and the preview matches the placed symbol

#### Scenario: Preview in sketch style
- **WHEN** a user edits a component type in the dark variant
- **THEN** the preview shows the sketch-style body, handwritten title and exact pins exactly as the canvas would draw that type in the dark variant

### Requirement: Upright component text
On the whiteboard canvas, a component's designator, type name and main property value SHALL always be drawn horizontally and upright, whatever the component's rotation: the designator and name centered above the part as shown, and the property value centered below it. Pin labels SHALL rotate together with the symbol body and pins, as before, and SHALL always be drawn.

#### Scenario: Rotated 180 degrees
- **WHEN** a user rotates `U1` to 180°
- **THEN** the body, pins and pin labels appear turned to the opposite side, and `U1`'s designator and name read left to right above the part

#### Scenario: Rotated 90 degrees
- **WHEN** a user rotates `R1` to 90° so that its pins are on the top and bottom
- **THEN** the designator, name and resistance value are drawn horizontally, centered above and below the rotated part

#### Scenario: Pin labels of a dense IC
- **WHEN** an `esp32-devkit-v1` is rotated to 90°
- **THEN** all of its pin labels are drawn, rotated with the part

#### Scenario: Unrotated parts unchanged
- **WHEN** a component has rotation 0
- **THEN** its text is drawn in the same positions as before this change

### Requirement: Part tooltip
Hovering a component's body SHALL show a tooltip with its designator and name and its pin labels grouped by the side they appear on screen, at any rotation, except while a component is being dragged. Hovering a pin SHALL show the pin tooltip instead.

#### Scenario: Tooltip on a rotated IC
- **WHEN** a user hovers the body of an ESP32 `U1` rotated to 90°
- **THEN** a tooltip shows `U1 ESP32 DevKit V1` and its pin labels for the top and bottom sides, in on-screen order

#### Scenario: Tooltip on an unrotated part
- **WHEN** a user hovers the body of an unrotated resistor `R1`
- **THEN** a tooltip shows `R1 Resistor` with pin `1` on the left and pin `2` on the right

#### Scenario: No tooltip while moving
- **WHEN** a user drags `U1` across the canvas
- **THEN** no part tooltip is shown until the drag ends

### Requirement: Subdued component titles
A component's designator and name SHALL be drawn with lower contrast than pin labels and property values, and beneath all wires and component bodies, so a wire or part crossing a title stays on top.

#### Scenario: Wire crosses a title
- **WHEN** a wire leaving the top pin of a vertical resistor `R1` passes through `R1`'s title
- **THEN** the wire is drawn over the title, and the title is shown in a muted color

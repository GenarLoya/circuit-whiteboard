# Spec Delta

## RENAMED Requirements

- FROM: `### Requirement: Blueprint canvas`
- TO: `### Requirement: Whiteboard canvas`

## MODIFIED Requirements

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

### Requirement: Custom component editor
The UI SHALL provide a form to create and edit a custom component type: name, category, designator prefix, size, properties and a pin table (id, label, side, offset, role, capabilities, voltage), with a live symbol preview and JSON import/export. The preview SHALL be drawn in the same sketch style and theme variant as the symbol on the canvas.

#### Scenario: Create in UI
- **WHEN** a user fills the form for a 4-pin sensor and saves
- **THEN** the component appears in the palette and the preview matches the placed symbol

#### Scenario: Preview in sketch style
- **WHEN** a user edits a component type in the dark variant
- **THEN** the preview shows the sketch-style body, handwritten title and exact pins exactly as the canvas would draw that type in the dark variant

# ui-theme Specification

## Purpose

Defines the app-wide hand-drawn visual theme: light and dark variants, typography, color handling and the stable sketch rendering of parts and wires, so every page looks consistent and stays legible.

## Requirements

### Requirement: Sketch style across the app
Every page SHALL use the same hand-drawn whiteboard style: a paper-like background, ink-colored text, pastel accents and controls with sketch-style borders. This applies to the home page, whiteboard editor, component library and component editor, and the "not found" page.

#### Scenario: Consistent pages
- **WHEN** a user visits the home page, a whiteboard, the component library and the component editor
- **THEN** each page shows the paper background, handwritten headings and sketch-style buttons and inputs

### Requirement: Light and dark variants
The theme SHALL have a light variant and a dark variant. Until the viewer chooses, the page SHALL follow the operating-system color-scheme preference, with light as the fallback when no preference is available.

#### Scenario: System prefers dark
- **WHEN** a viewer whose system prefers a dark color scheme opens any page without having chosen a theme
- **THEN** the page renders in the dark variant

#### Scenario: No preference
- **WHEN** a viewer's browser reports no color-scheme preference and no theme was chosen
- **THEN** the page renders in the light variant

### Requirement: Theme toggle
The top bar of every page SHALL offer a theme control with the choices Light, Dark and System. The choice SHALL apply immediately without reloading, SHALL be remembered in that browser across pages and visits, and SHALL NOT affect other viewers or the workspace.

#### Scenario: Choose dark
- **WHEN** a viewer selects Dark and then opens another page
- **THEN** both pages render in the dark variant without a reload being needed for the first

#### Scenario: Back to system
- **WHEN** a viewer who chose Dark selects System
- **THEN** the page follows the operating-system preference again

#### Scenario: No flash of the wrong theme
- **WHEN** a viewer who chose Dark loads a page
- **THEN** the page is never painted in the light variant before switching to dark

#### Scenario: Storage unavailable
- **WHEN** browser storage is blocked
- **THEN** the theme control still works for the current page and the page follows the system preference on the next load

### Requirement: Typography and legibility
Headings, buttons, designators, part names and wire labels SHALL use a handwritten typeface. Pin labels, ids, netlist text and code SHALL use a clean, non-handwritten typeface. All text SHALL meet a contrast ratio of at least 4.5:1 against its background in both variants.

#### Scenario: Pin labels readable
- **WHEN** a whiteboard with an ESP32 is shown at 100% zoom
- **THEN** the part's designator and name are handwritten and every pin label is drawn in the clean typeface

#### Scenario: Contrast in both variants
- **WHEN** muted helper text is shown in the light and in the dark variant
- **THEN** its contrast against the background is at least 4.5:1 in each

### Requirement: Stable sketch rendering
Component bodies and wires SHALL be drawn with hand-drawn, slightly irregular strokes. The irregularity of a given part or wire SHALL be stable: it depends only on that entity and its geometry, so it does not change between page loads or when unrelated entities change.

#### Scenario: No jitter on unrelated edits
- **WHEN** another participant changes `R2` while a viewer looks at `R1`
- **THEN** `R1` and its wires are drawn with exactly the same strokes as before the change

#### Scenario: Same look after reload
- **WHEN** a viewer reloads a whiteboard
- **THEN** every part and wire looks exactly as it did before the reload

### Requirement: Exact pins and connection points
Pins, wire endpoints, grid snapping and the areas used to click, hover and connect SHALL keep exact geometry, unaffected by the sketch strokes.

#### Scenario: Wire ends on the pin
- **WHEN** a wire connects `U1.GPIO4` to `R1.1`
- **THEN** each end of the drawn wire touches the exact center of its pin marker

#### Scenario: Hover and click targets
- **WHEN** a user hovers or clicks a pin or a wire
- **THEN** the same target is hit as with straight geometry, regardless of how the sketch stroke wobbles

### Requirement: Theme-aware display of user colors
Wire colors and component-type colors SHALL remain distinguishable from the background in both variants. Colors that would be unreadable, such as a black wire on dark paper or a white wire on light paper, SHALL be adjusted for display only. The stored color values SHALL NOT change.

#### Scenario: Black wire in dark variant
- **WHEN** a wire stored with color `#111827` is shown in the dark variant
- **THEN** it is drawn in a light ink color that is clearly visible, and the API still reports `#111827`

#### Scenario: Dark part color in light variant
- **WHEN** a component type with color `#1e3a8a` is shown in the light variant
- **THEN** its body is drawn with a pastel tint of that color and dark ink outline, with its labels readable

### Requirement: Self-hosted theme assets
The fonts and any rendering code the theme uses SHALL be served by the service itself. Pages SHALL make no requests to third-party hosts and SHALL render fully without internet access.

#### Scenario: Offline
- **WHEN** the service runs on a machine with no internet access and a user opens a whiteboard
- **THEN** the handwritten font and sketch rendering load and the page looks the same as when online

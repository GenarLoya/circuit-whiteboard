# Spec Delta

## ADDED Requirements

### Requirement: Breadboard view
The editor SHALL let users switch between the schematic and a breadboard view of the same workspace. The breadboard view SHALL be drawn to scale in the app's sketch style and theme, with pan and zoom, and the chosen view SHALL be part of the page address.

#### Scenario: Switch views
- **WHEN** a user switches to the breadboard view and reloads the page
- **THEN** the breadboard view is shown again, and the schematic is unchanged

#### Scenario: Empty layout
- **WHEN** a user opens the breadboard view of a workspace without boards
- **THEN** the view offers to add a board and lists the unplaced parts

#### Scenario: Live changes
- **WHEN** another participant seats a part
- **THEN** it appears in open breadboard views without a reload

### Requirement: Editing the breadboard layout
In the breadboard view users SHALL be able to add, move and remove boards, drag parts from the unplaced list or the component catalog into holes, move and rotate parts, draw cables by dragging between free holes or off-board pins, and run auto-wire.

#### Scenario: Add a new part
- **WHEN** a user drags a part from the catalog into free holes in the breadboard view
- **THEN** one revision adds it to the schematic and seats it there, and a rejected drop adds nothing

#### Scenario: Seating feedback
- **WHEN** a user drags a part over a board
- **THEN** the target holes are highlighted and holes that cannot be used are marked before release, and pins that would be left without a reachable hole are shown in a warning color

#### Scenario: Invalid drop
- **WHEN** a user releases a part where a pin has no free hole
- **THEN** the part returns to where it was and a message names the problem

#### Scenario: Routes while dragging
- **WHEN** a user drags a part or a board
- **THEN** cable routes are recalculated when the drag ends, not during it

### Requirement: Cable display
Cables SHALL be drawn with rounded corners, a small bridge where one crosses another, and their cut-list number. Selecting a cable SHALL show each segment's length, the tips, the slack and the cut length, and let the user type distances, edit bends, change the color and mark it as cut.

#### Scenario: Select a cable
- **WHEN** a user selects a cable with one bend
- **THEN** both segments show their length in millimeters and the panel shows the cut length

#### Scenario: Strip highlight
- **WHEN** a user hovers a hole
- **THEN** its strip is highlighted and a tooltip shows the hole name and its net

### Requirement: Cut list panel
The breadboard view SHALL provide a panel with the cut list, the cutting settings, the layout checks and the CSV export, refreshed after every revision.

#### Scenario: Find a cable
- **WHEN** a user clicks a row of the cut list
- **THEN** that cable is selected in the breadboard view

#### Scenario: Mark from the list
- **WHEN** a user ticks a row as cut
- **THEN** the cable is marked as cut and the remaining total updates

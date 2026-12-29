# Spec Delta

## Purpose

Defines the physical, to-scale layout of a circuit on solderless breadboards: the boards, where parts sit, the solid-core cables between holes, and how that layout is checked against the schematic.

## ADDED Requirements

### Requirement: Boards
A workspace SHALL hold zero or more breadboards of 830, 400 or 170 points, each placed at a position in whole hole pitches of 2.54 mm. Boards SHALL NOT overlap.

#### Scenario: Add a board
- **WHEN** a user adds an 830-point board
- **THEN** the layout contains a board with 63 columns, rows `a` to `j`, a center channel and two power rails on each long side

#### Scenario: Rail order
- **WHEN** an 830-point board is drawn with row 1 at the top and column `a` on the left
- **THEN** both rail pairs show `+` on the left and `−` on the right, and rail holes run from row 3 to row 61 in groups of five

#### Scenario: Mini board
- **WHEN** a user adds a 170-point board
- **THEN** the layout contains a board with 17 columns, rows `a` to `j` and no power rails

#### Scenario: Overlapping boards
- **WHEN** a client places a board over an existing one
- **THEN** the operation is rejected with a validation error and nothing changes

#### Scenario: Remove a board in use
- **WHEN** a user removes a board that has seated parts and cables
- **THEN** in one revision the board and the cables ending on it are removed and its parts become unplaced, while the schematic is unchanged

### Requirement: Board connectivity
Holes `a`–`e` of a column SHALL be one electrical strip, holes `f`–`j` another, and each power rail one strip. A board MAY be marked as having split rails, in which case each half of a rail SHALL be its own strip.

#### Scenario: Same half-column
- **WHEN** two part pins sit in `a12` and `d12` of a board
- **THEN** they are physically connected without a cable

#### Scenario: Across the channel
- **WHEN** two part pins sit in `e12` and `f12`
- **THEN** they are not physically connected

#### Scenario: Split rails
- **WHEN** a board is marked as having split rails
- **THEN** a pin in the left half of a rail is not connected to a pin in the right half of the same rail

### Requirement: Seating parts
A user SHALL be able to seat a part that has a board footprint so that each of its pins lands in its own free hole, rotated in 90° steps. Holes used by another pin or cable, or covered by a part's body, SHALL NOT be free.

#### Scenario: Seat a microcontroller
- **WHEN** a user seats an Arduino Nano across the center channel
- **THEN** its two pin rows occupy holes 6 pitches apart

#### Scenario: Part spanning two boards
- **WHEN** a part's pins land on free holes of two adjacent boards
- **THEN** the part is seated

#### Scenario: Occupied hole
- **WHEN** a client seats a part so that one pin lands on an occupied hole or on no hole
- **THEN** the operation is rejected with a validation error naming the pin

#### Scenario: Upright module
- **WHEN** a user seats a module with a right-angle header in the outer row of a mini board
- **THEN** its pins occupy that row, its body stands beyond the board edge, and the other holes stay free

#### Scenario: Flexible leads
- **WHEN** a user seats a resistor with its leads in `a5` and `a10`
- **THEN** the resistor is seated with that span, provided it is within the span its footprint allows

### Requirement: Reachable pins
Cables SHALL NOT end or pass under a part. The layout checks SHALL report each seated pin that needs a cable but whose strip has no uncovered free hole, and while a part is being placed the system SHALL provide which of its pins would keep one.

#### Scenario: 38-pin ESP32 in columns a and i
- **WHEN** a 38-pin ESP32 DevKitC has its pin rows in columns `a` and `i` of an 830-point board
- **THEN** every pin in column `i` keeps hole `j`, no pin in column `a` keeps a hole, and pins in column `a` that need a cable are reported

#### Scenario: Shifted by one column
- **WHEN** the same ESP32 is moved to columns `b` and `j`
- **THEN** every pin in column `b` keeps hole `a` and no pin in column `j` keeps a hole

#### Scenario: Rows 9 pitches apart
- **WHEN** a Keyestudio ESP32 Core Board has its pin rows in columns `b` and `i`
- **THEN** its pins keep holes `a` and `j`

#### Scenario: Across two boards
- **WHEN** each pin row of the ESP32 sits on a different board
- **THEN** the pins of both rows keep the holes of their strips that the module does not cover

### Requirement: Off-board parts
Any part SHALL be placeable off the boards at a free position, with its pins available as cable ends. A part whose type has no footprint SHALL only be placeable off-board and SHALL be marked as not to scale.

#### Scenario: Motor beside the board
- **WHEN** a user places a DC motor beside the board
- **THEN** cables can end at its pins

#### Scenario: No footprint
- **WHEN** a user places a custom part without a footprint
- **THEN** it is placed off-board, shown as not to scale, and cannot be seated in holes

### Requirement: Power rail parts
A `breadboard-power-rail` part in the schematic SHALL be placed by assigning it to a pair of rails of a board, so its positive pins belong to the `+` rail and its negative pins to the `−` rail without occupying holes.

#### Scenario: Assign rails
- **WHEN** a user assigns the power rail part to the top rails of a board
- **THEN** every hole of the top `+` rail is on the net of its positive pins

### Requirement: Placement follows the schematic
The layout SHALL refer to the schematic's component instances. Parts not yet placed SHALL be listed as unplaced, and changing the layout SHALL never change the schematic or its netlist.

#### Scenario: New schematic part
- **WHEN** a resistor is added to the schematic
- **THEN** it appears as unplaced in the breadboard layout

#### Scenario: Deleted schematic part
- **WHEN** a placed part is deleted from the schematic
- **THEN** its placement and any cables ending directly at its pins are removed in the same revision

### Requirement: Cables
A cable SHALL join two different ends, each a free hole or a pin of an off-board part, and MAY carry a color, a label and fixed bends. A hole SHALL hold at most one cable end or pin.

#### Scenario: Add a cable
- **WHEN** a user joins free holes `e12` and `a30`
- **THEN** the layout contains a cable between them and both holes become occupied

#### Scenario: Occupied end
- **WHEN** a client adds a cable ending in an occupied hole
- **THEN** the operation is rejected with a validation error naming the hole

### Requirement: Auto-wire
Auto-wire SHALL add, in one revision, cables that connect placed parts as the schematic requires and that the board strips do not already connect. It SHALL replace earlier auto-wired cables, and SHALL keep cables drawn or edited by a user and cables marked as cut.

#### Scenario: Wire the circuit
- **WHEN** all parts of a circuit are placed and the user runs auto-wire
- **THEN** every schematic net is physically connected, with no connection between different nets

#### Scenario: Already connected
- **WHEN** an LED lead and a resistor lead of one net sit in the same strip
- **THEN** auto-wire adds no cable between them

#### Scenario: Shared ground
- **WHEN** a ground net spans three or more strips and a `−` rail is unused
- **THEN** auto-wire connects the net through that rail

#### Scenario: Not enough holes
- **WHEN** a net cannot be completed because no free hole remains in a strip it needs
- **THEN** auto-wire adds the other cables and reports the connections it could not make

### Requirement: Cable routing
A cable without fixed bends SHALL be routed flat with horizontal and vertical segments, around part bodies and never along the same line as another cable. When no route around the parts exists, the cable SHALL still be drawn and SHALL be reported as passing over a part.

#### Scenario: Around a part
- **WHEN** a seated chip lies between the ends of a cable and there is room around it
- **THEN** the cable goes around the chip's body

#### Scenario: Neighboring cables
- **WHEN** two cables would follow the same path
- **THEN** they run side by side

#### Scenario: Same layout, same routes
- **WHEN** an unchanged layout is opened again
- **THEN** every cable has the same route and length

#### Scenario: Fixed bends
- **WHEN** a user gives a cable fixed bends
- **THEN** it passes through them exactly as given

### Requirement: Avoiding cable crossings
An automatically routed cable SHALL cross another cable only when no crossing-free route is available or that route would add more than 50 mm of path. Remaining crossings SHALL be counted in the layout.

#### Scenario: Short detour available
- **WHEN** a cable's direct route crosses another cable and a crossing-free route adds 15 mm
- **THEN** the cable takes the crossing-free route

#### Scenario: Unavoidable crossing
- **WHEN** a cable's end is enclosed by other cables and parts
- **THEN** the cable is routed with a crossing, and the layout reports it

### Requirement: Layout checks
The system SHALL compare the layout with the schematic and report, without blocking edits: schematic connections not yet realized, different nets joined physically, unplaced parts, and cables passing over parts.

#### Scenario: Missing connection
- **WHEN** a seated part is moved and its cable no longer reaches its strip
- **THEN** the checks name the net and the pins that are no longer connected

#### Scenario: Unintended connection
- **WHEN** a user seats pins of two different nets in the same strip
- **THEN** the checks report the short, naming both nets and the strip, and the placement is kept

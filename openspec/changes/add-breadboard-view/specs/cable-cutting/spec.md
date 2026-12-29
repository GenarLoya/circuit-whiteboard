# Spec Delta

## Purpose

Tells a builder how long to cut each solid-core cable of a breadboard layout before cutting it, and keeps those lengths reliable while the layout continues to change.

## ADDED Requirements

### Requirement: Cut length
Each cable's cut length SHALL be the sum of its segment lengths at 2.54 mm per hole pitch, plus two stripped tips, plus slack, rounded up to a whole millimeter.

#### Scenario: Straight cable
- **WHEN** a cable runs straight across 10 pitches with 7 mm tips and 3 mm slack
- **THEN** its path is 25.4 mm and its cut length is 43 mm

#### Scenario: Cable with a bend
- **WHEN** a cable runs 10 pitches and then 5 pitches at a right angle, with 7 mm tips and 3 mm slack
- **THEN** its path is 38.1 mm and its cut length is 56 mm

### Requirement: Cutting settings
Each workspace SHALL have a tip length, 7 mm by default, and a slack, 3 mm by default. Both SHALL accept values from 0 to 50 mm.

#### Scenario: Change the tip length
- **WHEN** a user sets the tip length to 8 mm
- **THEN** the cut length of every cable not marked as cut is recalculated

#### Scenario: Invalid value
- **WHEN** a client sets a negative slack
- **THEN** the change is rejected with a validation error

### Requirement: Measured distances
A user SHALL be able to type a measured distance in millimeters, from more than 0 to 5000, for any segment of a cable. It SHALL replace the calculated length of that segment, and the cable's bends SHALL become fixed so the value stays with its segment.

#### Scenario: Cable to a distant sensor
- **WHEN** a user sets a 60 mm segment to 220 mm
- **THEN** the cut length grows by 160 mm and the segment is shown as measured by hand

#### Scenario: Clear a measured distance
- **WHEN** a user clears the typed distance
- **THEN** the segment uses its calculated length again

#### Scenario: End or bends change
- **WHEN** an end or a bend of the cable is changed
- **THEN** typed distances of the segments that changed are discarded and the user is told

### Requirement: Estimated lengths
A cable ending at a part that is not to scale SHALL have its length marked as estimated until the segment reaching that part has a measured distance.

#### Scenario: Part without a footprint
- **WHEN** a cable ends at a part without a footprint
- **THEN** its length is marked as estimated in the view and in the cut list

#### Scenario: Measured afterwards
- **WHEN** the user types the distance of the segment that reaches that part
- **THEN** the length is no longer marked as estimated

### Requirement: Cables marked as cut
A user SHALL be able to mark a cable as cut. Its ends, route and cut length SHALL then stay fixed, whatever else changes, until the mark is removed.

#### Scenario: Layout changes after cutting
- **WHEN** a cable is marked as cut at 43 mm and other parts and cables are added
- **THEN** its route and its 43 mm length do not change

#### Scenario: Edit a cut cable
- **WHEN** a client changes the ends or bends of a cable marked as cut
- **THEN** the change is rejected with an error saying it is marked as cut

### Requirement: Cut list
The system SHALL produce a cut list with one row per cable giving its number, color, both ends, cut length, whether the length is estimated and whether it is cut, plus the total length per color and overall. The same number SHALL identify the cable in the breadboard view.

#### Scenario: List the cables
- **WHEN** a user opens the cut list of a layout with three red cables of 43, 56 and 30 mm
- **THEN** it shows three rows and a red total of 129 mm

#### Scenario: Remaining cable
- **WHEN** the 43 mm cable is marked as cut
- **THEN** the list also shows 86 mm of red still to cut

#### Scenario: Export
- **WHEN** a user exports the cut list
- **THEN** a CSV file with the same rows is downloaded

#### Scenario: Stable numbers
- **WHEN** a cable is removed
- **THEN** the numbers of the remaining cables do not change

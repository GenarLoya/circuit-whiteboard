# Spec Delta

## ADDED Requirements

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

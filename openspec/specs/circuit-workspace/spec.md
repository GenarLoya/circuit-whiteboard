# circuit-workspace Specification

## Purpose

Defines the circuit workspace: the shared, persistent document of placed components and wires that humans and agents edit, and the netlist and wiring information derived from it.

## Requirements

### Requirement: Workspace creation and identity
The system SHALL let a user create a workspace with a name and optional description. Each workspace SHALL receive a random UUID (version 4) as its identifier and a share link of the form `<base-url>/whiteboard/<uuid>` that opens the same workspace for any holder of the link.

#### Scenario: Create a workspace
- **WHEN** a user creates a workspace named "Plant watering"
- **THEN** the system returns a workspace with a new unique id, revision 0, no components, no wires, and a share link containing that id

#### Scenario: Open by share link
- **WHEN** a second client opens the share link of an existing workspace
- **THEN** it receives the same workspace content and current revision as the creator

#### Scenario: Unknown workspace
- **WHEN** a client requests a workspace id that does not exist
- **THEN** the system responds with a not-found error and creates nothing

#### Scenario: Malformed identifier
- **WHEN** a client requests `/whiteboard/not-a-uuid`
- **THEN** the system responds with a not-found error

### Requirement: Component instances
A workspace SHALL hold component instances. Each instance SHALL have a workspace-unique id, a reference designator (e.g. `R1`, `U1`), a component type from the library, a position on the canvas, a rotation of 0, 90, 180 or 270 degrees, and property values (e.g. resistance) allowed by its type.

#### Scenario: Place a component
- **WHEN** a client adds an instance of type `resistor` at (200, 120) with resistance "220Ω"
- **THEN** the workspace contains a new instance with a unique id, the next free designator such as `R1`, that position, rotation 0, and that property value

#### Scenario: Auto placement
- **WHEN** a client adds an instance without a position
- **THEN** the system places it at a canvas position that does not overlap the bounding box of any existing instance

#### Scenario: Unknown component type
- **WHEN** a client adds an instance whose type is not in the library
- **THEN** the operation is rejected with a validation error and the workspace is unchanged

#### Scenario: Designator conflict
- **WHEN** a client sets an instance's designator to one already used by another instance in the workspace
- **THEN** the operation is rejected with a validation error

### Requirement: Wires between pins
A workspace SHALL hold wires. Each wire SHALL connect exactly two endpoints, each identified by instance id and pin id, and MAY carry a color, a label and intermediate waypoints for display.

#### Scenario: Connect two pins
- **WHEN** a client adds a wire from `U1.GPIO4` to `R1.1`
- **THEN** the workspace contains a wire with a unique id joining those two pins

#### Scenario: Invalid endpoint
- **WHEN** a client adds a wire referencing a pin that the instance's component type does not define
- **THEN** the operation is rejected with a validation error naming the invalid endpoint

#### Scenario: Self-loop rejected
- **WHEN** a client adds a wire whose two endpoints are the same pin
- **THEN** the operation is rejected with a validation error

#### Scenario: Deleting an instance removes its wires
- **WHEN** an instance with three attached wires is deleted
- **THEN** the instance and all three wires are removed in the same revision

### Requirement: Revisioned operations
Every change to a workspace SHALL be applied as an operation (add, update or delete of an instance or wire, or a workspace rename). Each accepted operation SHALL increase the workspace revision by exactly one and be recorded with its actor (name and kind: human or agent) and timestamp. Several operations MAY be submitted as one atomic batch that produces one revision.

#### Scenario: Revision increments
- **WHEN** a workspace at revision 7 accepts an operation
- **THEN** its revision becomes 8 and the operation is recorded with revision 8, its actor and a timestamp

#### Scenario: Atomic batch
- **WHEN** a client submits a batch that adds two components and a wire between them
- **THEN** either all three changes are applied in a single new revision or, if any is invalid, none are applied and the error identifies the failing operation

#### Scenario: Change history
- **WHEN** a client requests the operations of a workspace since revision 5
- **THEN** it receives every operation with revision greater than 5 in revision order

### Requirement: Persistence
Workspaces, their content, their operation history and custom components SHALL survive a server restart.

#### Scenario: Restart
- **WHEN** the server is restarted after a workspace reached revision 12
- **THEN** opening the workspace returns the same content at revision 12

### Requirement: Netlist derivation
The system SHALL derive the nets of a workspace: each net is the set of pins transitively connected by wires, including pins that the component type declares as internally connected (e.g. multiple GND pins). Each net SHALL get a name taken from a power/ground pin role or a user label when available, otherwise a generated name.

#### Scenario: Transitive net
- **WHEN** wires connect `U1.GPIO4`–`R1.1` and `R1.1`–`J1.1`
- **THEN** the netlist contains one net with pins `U1.GPIO4`, `R1.1` and `J1.1`

#### Scenario: Ground net naming
- **WHEN** a net contains a pin whose role is ground
- **THEN** that net is named `GND`

#### Scenario: Microcontroller pin map
- **WHEN** a client requests the netlist of a workspace containing an ESP32 whose GPIO4 is wired to an LED through a resistor
- **THEN** the result lists, for the ESP32, each connected pin with its pin capabilities (e.g. digital, PWM, ADC) and the components and pins on the same net

### Requirement: Wiring guide
The system SHALL produce a human-readable, ordered list of wiring steps for a workspace, one per wire, naming both endpoints by designator, component name and pin label, with power and ground connections listed first.

#### Scenario: Generate guide
- **WHEN** a client requests the wiring guide of a workspace with a wire from ESP32 `GND` to LED cathode and a wire from ESP32 `GPIO4` to `R1` pin 1
- **THEN** the guide lists "Connect U1 (ESP32 DevKit) GND to D1 (LED) cathode (−)" before the GPIO4 step

### Requirement: Electrical checks
The system SHALL run advisory checks on a workspace and report warnings without blocking edits: required pins left unconnected, a net that joins a power pin and a ground pin directly, a net joining a 5 V supply to a pin marked 3.3 V-only, and two output-driving power supplies on the same net.

#### Scenario: Short circuit warning
- **WHEN** a wire connects an ESP32 `3V3` pin directly to its `GND` pin
- **THEN** the checks report a short-circuit warning naming the net and pins, and the wire is still saved

#### Scenario: Voltage mismatch warning
- **WHEN** a 5 V pin of an Arduino Uno is on the same net as an ESP32 GPIO pin
- **THEN** the checks report a voltage-level warning naming both pins

#### Scenario: Clean circuit
- **WHEN** a circuit has no rule violations
- **THEN** the checks return an empty warning list

### Requirement: Workspace listing and deletion
The system SHALL list workspaces (id, name, revision, last update) on the server and SHALL allow deleting a workspace, after which its share link returns not-found.

#### Scenario: Delete workspace
- **WHEN** a user deletes a workspace
- **THEN** it no longer appears in the list and its share link returns not-found

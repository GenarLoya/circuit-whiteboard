# component-library Specification

## Purpose

Defines the catalog of component types that can be placed on a workspace: the prebuilt components shipped with the system and the custom components users and agents add.

## Requirements

### Requirement: Component definition format
Each component type SHALL define: a stable id, a display name, a category, a designator prefix (e.g. `R`, `D`, `U`), symbol size, a list of pins and optional configurable properties with defaults. Each pin SHALL define an id, a label, a position on the symbol edge, an electrical role (power-in, power-out, ground, digital-io, analog-in, passive, …), optional capabilities (PWM, ADC, DAC, I2C-SDA, I2C-SCL, SPI-*, UART-TX/RX, touch), an optional voltage level and an optional required flag.

#### Scenario: Read a definition
- **WHEN** a client requests the definition of `esp32-devkit-v1`
- **THEN** it receives the name, category, designator prefix `U`, symbol size and every pin with its label, role, capabilities and voltage level

#### Scenario: Internally connected pins
- **WHEN** a component type declares pins `GND1` and `GND2` as the same internal net
- **THEN** wiring either pin places it on the same net in the netlist

### Requirement: Prebuilt catalog
The system SHALL ship with prebuilt, read-only component types available without any setup, covering at least: ESP32 DevKit V1, Arduino Uno, Arduino Nano, Raspberry Pi Pico, resistor, capacitor, LED, push button, potentiometer, DHT22, HC-SR04, SSD1306 I2C OLED, SG90 servo, 5 V relay module, breadboard power rail, USB 5 V supply and battery holder.

#### Scenario: Catalog available on first start
- **WHEN** the server starts with an empty database
- **THEN** listing the library returns every prebuilt type, marked as built-in

#### Scenario: Built-ins are read-only
- **WHEN** a client tries to update or delete a built-in component type
- **THEN** the request is rejected and the type is unchanged

### Requirement: Library browsing and search
The system SHALL list component types grouped by category and SHALL filter them by a text query matched against name, id, category and tags.

#### Scenario: Search
- **WHEN** a client searches the library for "temp"
- **THEN** the results include DHT22 and exclude resistor

### Requirement: Custom components
Users and agents SHALL be able to create, update and delete custom component types using the same definition format. The system SHALL validate a definition before saving: unique type id, unique pin ids, pin positions within the symbol bounds and known roles and capabilities.

#### Scenario: Create custom component
- **WHEN** a user creates a type `bme280-breakout` with pins VIN, GND, SCL, SDA
- **THEN** it appears in the library marked as custom and can be placed on any workspace

#### Scenario: Invalid definition
- **WHEN** a definition has two pins with the same id
- **THEN** it is rejected with a validation error naming the duplicate pin

#### Scenario: Delete a type in use
- **WHEN** a client deletes a custom type that has instances on any workspace
- **THEN** the deletion is rejected with an error listing the workspaces that use it

#### Scenario: Update a type in use
- **WHEN** a custom type in use is updated and a pin that has wires attached is removed
- **THEN** the update is rejected with an error naming the affected wires

### Requirement: Import and export definitions
The system SHALL export any component type as a JSON document and SHALL import a JSON document as a new custom component type, so definitions can be shared between servers.

#### Scenario: Round trip
- **WHEN** a custom type is exported and then imported into another server
- **THEN** the imported type has the same pins, properties and symbol geometry

#### Scenario: Import id collision
- **WHEN** an imported definition's id equals an existing type id
- **THEN** the import is rejected unless the client asks to overwrite a custom type, and built-in types are never overwritten

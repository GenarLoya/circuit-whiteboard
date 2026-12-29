# Spec Delta

## ADDED Requirements

### Requirement: Physical footprints
A component type MAY define a physical footprint: body size and its offset from the pins in millimeters and, for every pin, its position in whole hole pitches, or a minimum and maximum lead span for two-pin parts with flexible leads. A footprint MAY be marked as off-board only. Footprints SHALL be validated and included in import and export.

#### Scenario: Read a footprint
- **WHEN** a client requests the definition of `arduino-nano`
- **THEN** it includes a footprint with two rows of 15 pins, 6 pitches apart

#### Scenario: Incomplete footprint
- **WHEN** a client saves a type whose footprint omits one of its pins
- **THEN** it is rejected with a validation error naming the pin

#### Scenario: Type without a footprint
- **WHEN** an existing custom type has no footprint
- **THEN** it remains valid and works in the schematic as before

#### Scenario: Edited in the form
- **WHEN** a user edits and saves a custom type that has a footprint, using the component form
- **THEN** the footprint is kept

### Requirement: Built-in footprints
Built-in parts that plug into a breadboard SHALL define a footprint, covering at least: Arduino Nano, ESP32 DevKit V1, ESP32 38-pin DevKitC, Raspberry Pi Pico, resistor, capacitor, LED, RGB LED, push button, potentiometer, photoresistor, 74HC595, DHT22, SSD1306 OLED, 128x32 I2C LCD, I2C dot matrix, sound sensor and the S8050 and S8550 transistors.

#### Scenario: Seat common parts
- **WHEN** a user seats an ESP32 DevKit V1, a resistor and an LED on an 830-point board
- **THEN** every pin lands in a hole

### Requirement: Additional built-in modules
The catalog SHALL include a 38-pin ESP32 DevKitC, the 38-pin Keyestudio ESP32 Core Board and an 8-column LED dot matrix module with an I2C interface, as types separate from the 30-pin `esp32-devkit-v1` and the 16-pin `led-matrix-8x8`.

#### Scenario: Keyestudio core board
- **WHEN** a client requests the Keyestudio ESP32 Core Board type
- **THEN** it has the same pin order as the DevKitC, with its rows 9 pitches apart

#### Scenario: 38-pin ESP32
- **WHEN** a client requests the ESP32 DevKitC type
- **THEN** it has two rows of 19 pins, 10 pitches apart, and marks the pins wired to the flash memory as reserved

#### Scenario: I2C dot matrix
- **WHEN** a client requests the I2C dot matrix type
- **THEN** it has four pins in the order GND, VCC, SDA, SCL

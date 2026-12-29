# Tasks

## 1. Footprints

- [x] 1.1 Add the optional footprint to `library.ComponentType` with validation (all pins present, distinct positions, valid lead span); verify with table tests in `types_test.go`, including a type without a footprint
- [x] 1.2 Carry the footprint through create, update, import, export and the component form; verify with store tests and a form-save test showing it is kept
- [x] 1.3 Add footprints to the built-in parts named in the component-library spec, checked against datasheets and noted in `source`; verify with a test that each one validates and the Nano rows are 6 pitches apart
- [x] 1.4 Add the 38-pin ESP32 DevKitC, Keyestudio ESP32 Core Board and I2C dot matrix types, with pin order checked against vendor documents and the user's photos; verify with library tests for pin count, order and reserved flash pins
- [x] 1.5 Document the footprint format in `docs/api.md`; verify its JSON example imports successfully

## 2. Board geometry and connectivity

- [x] 2.1 Create `internal/breadboard` with the 830, 400 and 170 templates, hole names and lattice lookup; verify tests count exactly 830, 400 and 170 holes
- [x] 2.2 Implement strips, including split rails, and compare physical connectivity with the netlist; verify tests for missing connections, shorts and pins joined by a strip
- [x] 2.3 Implement seating rules: free holes, covered holes, rotation, flexible leads, parts spanning two boards, rail and off-board parts, upright modules and reachable pins; verify a test per scenario in the spec

## 3. Stored layout and operations

- [x] 3.1 Add migration `00002` and the model types; verify `db_test.go` migrates an existing database up and down with schematics intact
- [x] 3.2 Implement the board and placement operations, including moving a board with its contents and cascades on delete; verify service tests for atomicity, one revision per batch and survival of a restart
- [x] 3.3 Implement the cable and cutting-settings operations with stable numbers; verify service tests for occupied holes, limits and numbers after a removal

## 4. Routing and auto-wire

- [x] 4.1 Implement the A* router with bodies, side-by-side cables and crossing cost; verify tests for going around a part, parallel cables, a 15 mm detour and an unavoidable crossing
- [x] 4.2 Add the improvement passes and the per-revision cache; verify a determinism test and a benchmark under 300 ms for 100 cables on two 830 boards
- [x] 4.3 Implement `auto_wire` with rails and hole limits; verify tests that a 38-pin DevKitC in columns `b` and `j` of an 830 board, wired from its reachable side, with three modules on a mini board ends with no missing connections or shorts, that user and cut cables survive, and that lack of holes is reported, and that no cable ends or passes under a part

## 5. Lengths, cut list, API and MCP

- [x] 5.1 Implement cut lengths, typed distances, estimated lengths and the cut mark; verify tests with the spec's numbers (43 mm and 56 mm) and frozen cables
- [x] 5.2 Implement the cut list with totals, remaining length and CSV; verify tests for totals and for CSV cells that a spreadsheet could read as formulas
- [x] 5.3 Add the `breadboard` and `cut-list` endpoints; verify API tests including the `422` case, and document them in `docs/api.md`
- [x] 5.4 Add `get_breadboard` and `get_cut_list` and the new operations to MCP; verify MCP tests for both spec scenarios, and document them in `docs/mcp.md`

## 6. Breadboard view

- [x] 6.1 Add the view switch, `?view=breadboard`, and to-scale drawing of boards, parts, holes and the unplaced list in both themes; verify in the browser that reload keeps the view and the schematic is unchanged
- [x] 6.2 Add board and part editing with hole highlighting and invalid-drop handling; verify in the browser with an ESP32, a resistor and an off-board motor
- [x] 6.3 Draw cables with rounded corners, bridges and numbers, and add cable drawing, bend editing and auto-wire; verify in the browser that routes update after a drop and in a second open tab
- [x] 6.4 Add the cable panel (segments, typed distances, color, cut mark); verify that typing a distance changes the cut length by the difference
- [x] 6.5 Add the cut list panel with settings, checks, row selection and CSV download; verify the totals match the API
- [x] 6.6 Add a README guide covering solid-core wire, tips, slack and differences between board brands; verify its steps in the running app
- [x] 6.7 Let users add catalog parts from the breadboard view, added to the schematic and placed in one revision; verify in the browser with a seated part, a rejected drop and a click

## 7. Integration checks

- [x] 7.1 Run `go vet ./...` and `go test ./...`; verify both pass
- [ ] 7.2 Build the user's circuit (38-pin ESP32 on an 830 board; LCD, dot matrix and microphone on a mini board) from the cut list and compare at least five printed-to-scale or physically measured cables with their listed lengths; verify none is short (needs the user)

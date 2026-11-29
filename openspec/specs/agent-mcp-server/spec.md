# agent-mcp-server Specification

## Purpose

Lets AI agents use the whiteboard through the Model Context Protocol: open a workspace from its share link, understand the circuit well enough to write firmware, and build circuits a human can follow on the canvas.

## Requirements

### Requirement: MCP endpoint
The server SHALL expose an MCP server over Streamable HTTP at `/mcp` on the same host and port as the web UI, and the same binary SHALL offer a stdio mode that proxies to a running server, for agents that only support stdio.

#### Scenario: Connect over HTTP
- **WHEN** an MCP client initializes a session at `<base-url>/mcp`
- **THEN** it receives the server's name, version and its tool and resource lists

#### Scenario: Connect over stdio
- **WHEN** an agent launches the binary in stdio mode pointing at a running server URL
- **THEN** it can call the same tools with the same results as over HTTP

### Requirement: Workspace addressing by link
Every workspace-scoped tool SHALL accept either a workspace id or a full share link and resolve it to the workspace, returning a clear error if it does not exist.

#### Scenario: Pasted link
- **WHEN** an agent calls `open_workspace` with `http://localhost:8080/whiteboard/3f2b9c1e-8d4a-4c7e-9b1a-6e5d2f0a7c44`
- **THEN** the tool returns that workspace's name, revision, components and wires, and the agent appears as present in the UI

### Requirement: Read tools
The MCP server SHALL provide tools to: list workspaces, open/read a workspace, list and search the component library, get a component definition, get the netlist with microcontroller pin map, get the wiring guide, and run electrical checks. Read results SHALL include both a concise text summary and structured JSON.

#### Scenario: Firmware context
- **WHEN** an agent calls `get_netlist` on a workspace with an ESP32 wired to a DHT22 data pin on GPIO15 and an LED on GPIO2
- **THEN** the result states that GPIO15 connects to the DHT22 DATA pin and GPIO2 drives the LED through R1, with component types and property values

### Requirement: Edit tools
The MCP server SHALL provide tools to: create a workspace, add/update/delete components, connect/disconnect pins, apply an atomic batch of operations, and create a custom component type. Edits SHALL go through the same validation, revisioning and live broadcast as UI edits, attributed to the agent.

#### Scenario: Agent models a circuit
- **WHEN** an agent calls `apply_operations` adding an ESP32, a 220Ω resistor, an LED and three wires
- **THEN** one new revision is created and a human viewing the workspace sees the whole circuit appear at once, attributed to the agent

#### Scenario: Pins by label
- **WHEN** an agent connects `U1` pin `GPIO4` using the pin label rather than the internal pin id
- **THEN** the endpoint is resolved by label, or rejected with the list of valid pins if the label is ambiguous or unknown

#### Scenario: Validation error is actionable
- **WHEN** an agent references a component type that does not exist
- **THEN** the tool returns an error result naming the type and suggesting the closest matching library ids

### Requirement: Layout assistance for agent-built circuits
When an agent adds components without positions, the system SHALL place them in a readable arrangement: microcontrollers centered, other parts placed near the microcontroller pins they connect to, and no overlaps.

#### Scenario: Readable default layout
- **WHEN** an agent adds an ESP32 and four peripherals without coordinates
- **THEN** the components are placed without overlapping and each peripheral sits on the side of the ESP32 where its connected pins are

### Requirement: Resources
The MCP server SHALL expose each workspace as a readable resource (`circuit://workspace/{id}`) and the library as a resource (`circuit://library`). The MCP server SHALL NOT push change notifications to agents; agents learn about human edits only by reading.

#### Scenario: Read workspace resource
- **WHEN** an agent reads `circuit://workspace/{id}`
- **THEN** it receives the current workspace content and revision

#### Scenario: No push to agents
- **WHEN** a human edits a workspace that an agent has open
- **THEN** no notification is sent to the agent's MCP session, and the agent's next read returns the updated content

### Requirement: Change awareness
The MCP server SHALL provide a tool returning the operations of a workspace since a given revision, so an agent can learn what the human changed since it last looked.

#### Scenario: What changed
- **WHEN** an agent calls `get_changes` with `since_revision` 14 after a human made three edits
- **THEN** it receives the three operations with their actor, revision and a one-line description each

# circuit-api Specification

## Purpose

Exposes workspaces, the component library and derived circuit information over a JSON HTTP API for scripts, tools and integrations other than MCP.

## Requirements

### Requirement: Resource endpoints
The API SHALL be served under `/api/v1` and SHALL expose: workspaces (list, create, get, rename, delete), component instances and wires within a workspace (add, update, delete), atomic operation batches, operation history since a revision, the component library (list, search, get, create, update, delete, import, export), and per-workspace netlist, wiring guide and electrical checks.

#### Scenario: Get workspace
- **WHEN** a client sends `GET /api/v1/workspaces/{id}`
- **THEN** it receives `200` with the workspace id, name, revision, instances and wires as JSON

#### Scenario: Netlist endpoint
- **WHEN** a client sends `GET /api/v1/workspaces/{id}/netlist`
- **THEN** it receives `200` with the derived nets and the per-microcontroller pin map

### Requirement: Actor attribution
Write requests SHALL accept an actor name and kind (via request headers); when absent the actor defaults to an anonymous human. The actor SHALL be recorded on the resulting operation and broadcast to live subscribers.

#### Scenario: Agent header
- **WHEN** a client adds a wire with headers identifying actor "firmware-bot" of kind agent
- **THEN** the recorded operation and the broadcast event name "firmware-bot" as an agent

### Requirement: Error responses
The API SHALL return JSON errors with a machine-readable code and message, using `400` for malformed input, `404` for unknown resources, `409` for revision conflicts or in-use deletions, and `422` for validation failures.

#### Scenario: Validation error
- **WHEN** a client adds a wire to a pin that does not exist
- **THEN** the response is `422` with code `invalid_endpoint` and a message naming the pin

#### Scenario: Conflict
- **WHEN** a write supplies an expected revision that is stale for the touched entity
- **THEN** the response is `409` with code `revision_conflict` and the current revision

### Requirement: Write responses include revision
Every successful write SHALL return the new workspace revision and the created or updated entities, including server-assigned ids and designators.

#### Scenario: Created ids
- **WHEN** a client adds a component without a designator
- **THEN** the response contains the new instance id, its assigned designator and the new revision

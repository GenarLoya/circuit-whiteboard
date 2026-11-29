# realtime-collaboration Specification

## Purpose

Keeps every human and agent viewing a workspace in sync: changes made by anyone appear for everyone within moments, with visible presence and attribution.

## Requirements

### Requirement: Live change stream
The system SHALL provide a per-workspace server-sent event stream for browser clients. Every accepted operation SHALL be delivered to every subscriber of that workspace, in revision order, with its revision, actor and changed entities, regardless of whether it came from the web UI, the REST API or MCP. Agents using MCP are not subscribers; they see changes by reading the workspace.

#### Scenario: Agent edit appears for human
- **WHEN** an agent adds a component through MCP while a human has the workspace open in a browser
- **THEN** the component appears on the human's canvas within 1 second without a page reload, attributed to the agent

#### Scenario: Human edit visible to agent
- **WHEN** a human moves a component in the browser
- **THEN** a subsequent read of the workspace by the agent returns the new position and revision

### Requirement: Gap-free resume
A subscriber SHALL be able to reconnect from its last seen revision and receive every operation it missed. If the missed operations are no longer available, the system SHALL tell the subscriber to reload a full snapshot.

#### Scenario: Reconnect after network drop
- **WHEN** a browser that last saw revision 20 reconnects while the workspace is at revision 24
- **THEN** it receives revisions 21 through 24 in order before any new events

#### Scenario: Too far behind
- **WHEN** a subscriber reconnects from a revision older than the retained history
- **THEN** it receives a resync event and fetches the full current workspace

### Requirement: Presence
The system SHALL track who is connected to a workspace (display name and kind: human or agent) and broadcast join and leave events. Clients SHALL be able to publish an ephemeral cursor position and current selection that are broadcast but not stored in the operation log.

#### Scenario: Agent presence
- **WHEN** an agent opens or edits a workspace through MCP
- **THEN** humans viewing the workspace see the agent listed as present until 5 minutes pass without any agent activity on it

#### Scenario: Leave
- **WHEN** a browser tab is closed
- **THEN** other participants see that participant removed within 30 seconds

### Requirement: Concurrent edit resolution
Concurrent operations SHALL be applied in the order the server receives them. Updates to different fields or entities SHALL both take effect; updates to the same field SHALL resolve last-writer-wins. An operation that references an entity deleted by an earlier operation SHALL be rejected, and the rejected client SHALL receive the error and the current state of that entity.

#### Scenario: Different fields
- **WHEN** a human moves `R1` while an agent changes `R1`'s resistance at the same time
- **THEN** `R1` ends with both the new position and the new resistance

#### Scenario: Edit after delete
- **WHEN** an agent deletes `D1` and a human then submits a move of `D1`
- **THEN** the move is rejected with a not-found error and the human's canvas no longer shows `D1`

### Requirement: Optimistic revision guard
A client MAY submit an operation with an expected base revision. If supplied and the workspace has advanced past it with a change to any entity the operation touches, the system SHALL reject the operation with a conflict error carrying the current revision.

#### Scenario: Stale write rejected
- **WHEN** an agent read revision 10, a human changed `U1` at revision 11, and the agent then updates `U1` with expected base revision 10
- **THEN** the update is rejected with a conflict error stating revision 11

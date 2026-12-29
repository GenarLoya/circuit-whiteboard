# Spec Delta

## ADDED Requirements

### Requirement: Breadboard tools
The MCP server SHALL provide tools to read the breadboard layout and the cut list, and SHALL accept layout operations, including auto-wire, in `apply_operations`.

#### Scenario: Agent reads the cut list
- **WHEN** an agent calls `get_cut_list` on a workspace with a breadboard layout
- **THEN** it receives each cable's number, color, ends and cut length in millimeters, and the totals

#### Scenario: Agent lays out a circuit
- **WHEN** an agent calls `apply_operations` adding a board, seating the parts and running auto-wire
- **THEN** one new revision is created and a human in the breadboard view sees the layout appear, attributed to the agent

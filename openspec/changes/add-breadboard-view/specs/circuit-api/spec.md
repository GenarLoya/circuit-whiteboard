# Spec Delta

## ADDED Requirements

### Requirement: Breadboard endpoints
The API SHALL expose, per workspace, the breadboard layout with its cable routes, lengths and checks, and the cut list as JSON or CSV. Layout changes SHALL be accepted as operations in the existing atomic batch endpoint.

#### Scenario: Read the layout
- **WHEN** a client sends `GET /api/v1/workspaces/{id}/breadboard`
- **THEN** it receives `200` with the revision, boards, placements, unplaced parts, cables with route and cut length, and checks

#### Scenario: Cut list as CSV
- **WHEN** a client sends `GET /api/v1/workspaces/{id}/cut-list?format=csv`
- **THEN** it receives the cut list as `text/csv`

#### Scenario: Invalid placement
- **WHEN** a batch seats a part on an occupied hole
- **THEN** the response is `422` naming the failing operation and the pin, and no change is applied

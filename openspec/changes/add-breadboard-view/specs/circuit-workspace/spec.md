# Spec Delta

## MODIFIED Requirements

### Requirement: Revisioned operations
Every change to a workspace SHALL be applied as an operation (add, update or delete of an instance, wire, breadboard, part placement or cable, a change of cutting settings, or a workspace rename). Each accepted operation SHALL increase the workspace revision by exactly one and be recorded with its actor (name and kind: human or agent) and timestamp. Several operations MAY be submitted as one atomic batch that produces one revision.

#### Scenario: Revision increments
- **WHEN** a workspace at revision 7 accepts an operation
- **THEN** its revision becomes 8 and the operation is recorded with revision 8, its actor and a timestamp

#### Scenario: Atomic batch
- **WHEN** a client submits a batch that adds two components and a wire between them
- **THEN** either all three changes are applied in a single new revision or, if any is invalid, none are applied and the error identifies the failing operation

#### Scenario: Change history
- **WHEN** a client requests the operations of a workspace since revision 5
- **THEN** it receives every operation with revision greater than 5 in revision order

#### Scenario: Breadboard change
- **WHEN** a client seats a part and adds a cable in one batch
- **THEN** both changes are applied in a single new revision, recorded with their actor and broadcast like schematic changes

# Spec Delta

## ADDED Requirements

### Requirement: Automatic schema migration
On startup the service SHALL bring the database in the data directory to the latest schema version it supports before serving requests, applying each pending migration exactly once and in order. A migration that fails SHALL leave the database at the last version that succeeded, and the service SHALL exit with a non-zero status and an error naming the failed version.

#### Scenario: Fresh data directory
- **WHEN** the service starts with an empty data directory
- **THEN** it creates the database at the latest schema version and serves requests

#### Scenario: Upgrade with pending migrations
- **WHEN** a newer image that adds a migration is started on a volume written by the previous image
- **THEN** the pending migration is applied before `GET /readyz` returns 200, and all existing workspaces open at their previous revisions

#### Scenario: Restart with nothing pending
- **WHEN** the service is restarted on a database that is already at the latest version
- **THEN** no migration is applied again and the data is unchanged

#### Scenario: Migration fails
- **WHEN** a pending migration fails while it is being applied
- **THEN** the service exits with a non-zero status, logs an error naming that migration's version, and the database stays at the previous version

### Requirement: Databases from earlier releases
The service SHALL upgrade in place a database created by any earlier release, including releases that recorded the schema version differently, without re-creating tables or losing data and without operator action.

#### Scenario: Database written before the migration tooling change
- **WHEN** the service starts on a `/data/circuitwb.db` created by the release before this change
- **THEN** it starts normally, the existing schema is not re-applied, and every workspace, operation history entry and custom component is still present

### Requirement: Database newer than the binary
The service SHALL refuse to start on a database whose schema version is newer than the latest version the binary supports, exiting with a non-zero status and an error that states both versions. It SHALL NOT modify that database.

#### Scenario: Older image on a newer volume
- **WHEN** an operator starts an older image on a volume already migrated by a newer image
- **THEN** the container exits with a non-zero status, logs the database's version and the binary's latest version, and the database file is left unchanged

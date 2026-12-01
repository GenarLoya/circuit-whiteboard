# service-deployment Specification

## Purpose

Defines how the circuit whiteboard service is packaged and run as a Docker container: configuration, persistent data, health reporting, public URLs behind proxies and clean shutdown.

## Requirements

### Requirement: Container image
The service SHALL be distributed as a Docker image containing a single statically linked binary with all web assets and built-in components embedded. The image SHALL run as a non-root user and SHALL listen on port 8080 on all interfaces by default.

#### Scenario: Run the image
- **WHEN** an operator runs `docker run -p 8080:8080 -v circuitwb-data:/data <image>`
- **THEN** the home page, REST API, whiteboard editor and MCP endpoint are reachable at `http://localhost:8080`

#### Scenario: Non-root
- **WHEN** an operator inspects the running container's process
- **THEN** it is not running as uid 0

#### Scenario: New assets after an upgrade
- **WHEN** the service is upgraded to a build whose embedded web assets changed and a user reloads a page
- **THEN** the page references the assets with a new content-derived version and the browser loads the new assets instead of cached ones

### Requirement: Environment configuration
The service SHALL read its configuration from environment variables, with command-line flags overriding them: listen address, data directory, public base URL, and log level. Invalid values SHALL make the service exit at startup with a non-zero status and a message naming the variable.

#### Scenario: Custom port
- **WHEN** the container is started with `CIRCUITWB_ADDR=:9090`
- **THEN** the service listens on port 9090

#### Scenario: Invalid configuration
- **WHEN** `CIRCUITWB_PUBLIC_URL` is set to `not a url`
- **THEN** the container exits with a non-zero status and logs an error naming `CIRCUITWB_PUBLIC_URL`

### Requirement: Persistent data volume
All persistent state (workspaces, operation history, custom components) SHALL be stored under the configured data directory, `/data` by default in the image, so that mounting a volume there preserves state across container restarts, re-creation and image upgrades.

#### Scenario: Container replaced
- **WHEN** the container is removed and a new container from a newer image is started with the same volume mounted at `/data`
- **THEN** all existing workspaces open at their previous revisions

### Requirement: .env file configuration
The service SHALL load configuration variables from a `.env` file in the working directory when one exists, and SHALL start normally when it does not. Precedence SHALL be: command-line flags, then variables already set in the process environment, then `.env`. The repository SHALL commit a `.env.example` listing every variable with its default and SHALL ignore `.env` for version control and Docker build contexts.

#### Scenario: Value from .env
- **WHEN** `.env` contains `CIRCUITWB_ADDR=127.0.0.1:9000` and the service is started with no flags or environment override
- **THEN** the service listens on `127.0.0.1:9000`

#### Scenario: Environment overrides .env
- **WHEN** `.env` contains `CIRCUITWB_LOG_LEVEL=info` and the process is started with `CIRCUITWB_LOG_LEVEL=debug`
- **THEN** the effective log level is `debug`

#### Scenario: No .env file
- **WHEN** the service starts in a directory without `.env`
- **THEN** it starts with defaults and logs no error

#### Scenario: Malformed .env
- **WHEN** `.env` contains a line that is not `KEY=VALUE`, a comment or blank
- **THEN** the service exits with a non-zero status and an error naming the file and line number

#### Scenario: Compose uses .env
- **WHEN** an operator copies `.env.example` to `.env`, edits values and runs `docker compose up -d`
- **THEN** the container runs with those values

### Requirement: Local development data location
When run outside the container without a configured data directory, the service SHALL store its database under `.data/` in the current working directory, creating it if missing. The repository SHALL ignore `.data/` for version control and for Docker build contexts.

#### Scenario: Local run
- **WHEN** a developer runs the service from the repository root with no data-directory setting
- **THEN** the database is created at `.data/circuitwb.db` and `git status` shows no new files

#### Scenario: Not in image build
- **WHEN** a developer builds the Docker image after running the service locally
- **THEN** the build context does not include the `.data/` directory

### Requirement: Public base URL
Share links and the MCP URL shown in the UI SHALL use the configured public base URL (e.g. `https://circuits.example.com`). When it is not configured, they SHALL be derived from the incoming request's host and scheme, honoring `X-Forwarded-Host` and `X-Forwarded-Proto`.

#### Scenario: Behind a reverse proxy
- **WHEN** `CIRCUITWB_PUBLIC_URL=https://circuits.example.com` and a workspace is created
- **THEN** its share link is `https://circuits.example.com/whiteboard/<uuid>`

### Requirement: Health checks
The service SHALL expose `GET /healthz` (process alive) and `GET /readyz` (database reachable) returning 200 when healthy and 503 otherwise, and the image SHALL declare a Docker HEALTHCHECK that uses them without requiring a shell or extra tools in the image.

#### Scenario: Healthy container
- **WHEN** the service has started and the database is writable
- **THEN** `docker ps` reports the container as healthy

### Requirement: Graceful shutdown
On SIGTERM or SIGINT the service SHALL stop accepting new connections, close open event streams so browsers reconnect, finish in-flight writes, close the database and exit with status 0 within 10 seconds.

#### Scenario: docker stop
- **WHEN** an operator runs `docker stop` while a browser has a whiteboard open
- **THEN** the container exits with status 0 and no accepted operation is lost

### Requirement: Event streams through proxies
Event-stream responses SHALL disable proxy buffering and send a heartbeat at least every 25 seconds so that live updates work behind common reverse proxies.

#### Scenario: Idle stream behind proxy
- **WHEN** a whiteboard is open with no edits for 5 minutes behind a reverse proxy with a 60-second idle timeout
- **THEN** the event stream stays connected

### Requirement: Structured logs to stdout
The service SHALL write logs to stdout/stderr as structured JSON lines (timestamp, level, message, request method, path, status, duration) and SHALL NOT write log files.

#### Scenario: Request log
- **WHEN** a client sends `GET /api/v1/workspaces`
- **THEN** `docker logs` shows a JSON line with method `GET`, that path, status 200 and the duration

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

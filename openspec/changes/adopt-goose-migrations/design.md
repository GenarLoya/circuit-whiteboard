# Design

## Context

`internal/db` owns the SQLite file. `db.Open` takes an exclusive `flock` on `<dataDir>/.lock` and then calls `db.OpenFile`, which opens `modernc.org/sqlite` with a single connection (`SetMaxOpenConns(1)`) and runs `migrate()`. `migrate()` keeps a one-row `schema_version` table and applies entries of a Go `migrations` slice, each in its own transaction. Only one migration has ever shipped, so every deployed database is at `schema_version = 1`. `db.OpenFile` is also the entry point for the test helpers in `library`, `workspace`, `api` and `realtime`.

The process logger is a JSON `slog` handler installed as the default in `cmd/circuitwb/main.go`. The requirements this design has to meet are in `specs/service-deployment/spec.md`.

## Goals / Non-Goals

**Goals:**
- goose v3 (pinned to `v3.30.2`, the current release) applies all schema changes at startup, from SQL files embedded in the binary.
- Existing `schema_version = 1` databases are adopted without re-running DDL.
- `db.Open` and `db.OpenFile` keep their signatures, so no caller changes.

**Non-Goals:**
- No `migrate` / `down` subcommand in `circuitwb`, and no running of down migrations at runtime. Down sections are written so a developer can use them by hand.
- No Go-function migrations yet. The design leaves room for them (see Decisions), but none are added.
- No change to the driver, the connection settings or the data-directory lock.

## Decisions

### 1. Provider API, not the global `goose.Up`
Use `goose.NewProvider(goose.DialectSQLite3, sqldb, migrationsFS, ...)` and `provider.Up(ctx)`.

- The Provider takes its own `fs.FS` and options, whereas `goose.SetBaseFS` / `goose.SetDialect` mutate package globals. Tests open many databases in parallel, so globals are a hazard.
- Options: `WithDisableGlobalRegistry(true)`, so a stray `goose.AddMigration` in an `init()` can't leak in; Go migrations, when needed, are passed explicitly with `WithGoMigrations`. `migrate()` logs each result `Up` returns as an `applied migration` JSON line through `slog.Default()`, including migrations applied before a failure. goose's own `WithSlog` was dropped during implementation: it only logs together with `WithVerbose(true)`, which also logs "no migrations to run" on every start.
- `goose.DialectSQLite3` only selects SQL for the version table. It works with `modernc.org/sqlite` through `database/sql`, so we don't need CGO or `mattn/go-sqlite3`.
- Alternative considered: the legacy `goose.Up(db, dir)` API. Rejected because of its globals.

### 2. Embedded SQL files with goose annotations
Migrations live in `internal/db/migrations/` as `NNNNN_description.sql` files, embedded with `//go:embed migrations/*.sql` and passed to the provider through `fs.Sub(..., "migrations")`.

- `00001_initial_schema.sql` holds the existing DDL verbatim under `-- +goose Up`, and drops the five tables in reverse dependency order under `-- +goose Down`.
- Versions are sequential integers (`goose create -s`), not timestamps. This is one deployable with linear history, and goose rejects out-of-order versions by default anyway.
- goose runs each SQL migration in its own transaction by default, so a failed migration rolls back and its version row isn't written. That satisfies the spec's "Migration fails" scenario without extra code. Migrations must not use `-- +goose NO TRANSACTION` unless a statement truly can't run in a transaction.
- Alternative considered: keep SQL as Go strings and register them as Go migrations. Rejected: SQL files are diffable and can be run with the goose CLI.

### 3. Refuse a newer database ourselves
goose does nothing when the database already has versions beyond the newest file: `Up` reports "no migrations to run" and returns successfully. The spec requires refusing to start, so before calling `Up`, `migrate()` calls `provider.GetVersions(ctx)`. If `current > target` it returns `fmt.Errorf("database schema version %d is newer than this binary supports (%d)", current, target)`, the same message as today, without writing anything.

### 4. Adopt legacy databases in one transaction before goose runs
Before building the provider, `migrate()` checks `sqlite_master` for the two version tables:

| `schema_version` | `goose_db_version` | Action |
|---|---|---|
| absent | any | nothing; goose handles fresh and goose-managed databases |
| present | absent | adopt (below) |
| present | present | drop the leftover `schema_version` (an earlier adoption was interrupted after goose's table was created) |

Adoption reads the legacy version and requires it to be exactly `1`. Any other value is an error naming it, since no release ever wrote another. Then, in a single transaction:
1. create goose's table via `database.NewStore(database.DialectSQLite3, "goose_db_version")` and `store.CreateVersionTable`;
2. `store.Insert` version `0` (goose requires the zero row) and version `1`;
3. `DROP TABLE schema_version`.

Using goose's own `Store` instead of hand-written `CREATE TABLE goose_db_version ...` keeps the table's layout in step with the pinned goose version. Because everything happens in one transaction, a crash leaves either the untouched legacy database or a fully adopted one.

- Alternative considered: make `00001` idempotent with `CREATE TABLE IF NOT EXISTS` and let goose "re-apply" it on legacy databases. Rejected: it hides schema drift, and every later migration would need the same care.
- Alternative considered: keep `schema_version` in place so pre-goose binaries can still start. Rejected, as the proposal says: an old binary would then run against a schema newer than it knows, without noticing.

### 5. Where it runs
`migrate()` stays a private method called from `db.OpenFile`, so it still runs under `db.Open`'s directory lock and before the server's HTTP listener starts. That is what makes `/readyz` return 200 only after migration. goose's own session locker is unnecessary and stays off: SQLite has no advisory locks, and the `flock` already gives us single-instance access.

### 6. Tests
- `TestOpenTwiceMigratesOnce` asserts via `provider.GetDBVersion` (or `MAX(version_id)` from `goose_db_version`) that the version equals the newest embedded file, instead of reading `len(migrations)`. A small unexported helper exposes the embedded latest version to tests.
- New tests:
  - legacy adoption: build a database with the old DDL plus `schema_version = 1` and a row of data, open it, and assert the data survives, `schema_version` is gone and goose reports version 1;
  - newer database refused: insert version 999 into `goose_db_version`, open it, and assert the error and that the file is unchanged;
  - failed migration rolls back: use a provider over an `fstest.MapFS` holding a broken `00002` and assert the version stays at 1.

## Risks / Trade-offs

- [Rolling back to a pre-goose image fails after the first start on goose, because `schema_version` is gone] → `docs/deploy.md` gets an explicit note: back up `circuitwb.db` (the existing `.backup` command) before upgrading across this release, and roll back by restoring that backup.
- [goose's `goose_db_version` layout may change in a future goose release] → goose is pinned in `go.mod` and its Store manages its own table. Upgrading goose is a deliberate dependency bump, covered by the adoption and refusal tests.
- [New transitive dependencies in a single-binary image] → the core `goose/v3` package registers no database drivers, but its full dependency list hasn't been checked yet. During implementation, compare `go list -deps ./cmd/circuitwb` and the image size before and after, and confirm the build stays `CGO_ENABLED=0`.
- [An interrupted adoption leaves both tables] → covered by the third row of the adoption table: drop the leftover `schema_version`. The transaction makes this unreachable in practice, but it is cheap to handle.

## Migration Plan

1. Ship the release as usual: `git pull && docker compose up -d --build`. On first start, a legacy database is adopted (one log line), then goose reports no pending migrations.
2. Before upgrading, operators take a backup with the existing `.backup` command in `docs/deploy.md`.
3. Rollback: stop the container, restore the backup into the volume and start the previous image tag. If the previous image is started on an adopted database by mistake, it doesn't corrupt data, but it doesn't start either. It creates `schema_version` at version 0, then fails on `CREATE TABLE workspaces` because the table exists, which rolls back its migration. The leftover `schema_version` is the third row of the adoption table in Decision 4, so a later goose binary drops it and starts normally.

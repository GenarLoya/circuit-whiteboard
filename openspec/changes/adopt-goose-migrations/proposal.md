# Proposal

## Why

Schema migrations are applied by a hand-rolled runner in `internal/db/db.go`: a Go slice of SQL strings whose index is the version, tracked in a one-row `schema_version` table. That was enough for the first schema, but it has no down migrations, no Go-function migrations for data backfills, no per-file SQL that reviewers can diff, and no tooling to inspect or apply versions outside the running service. Moving to [pressly/goose](https://github.com/pressly/goose) now, while there is only one migration, is the cheapest point to switch.

## What Changes

- Replace the `migrations` slice and `migrate()` in `internal/db` with goose (`github.com/pressly/goose/v3`), using its `Provider` API with the SQLite dialect and the existing `modernc.org/sqlite` driver.
- Move the schema into versioned SQL files (`internal/db/migrations/00001_initial_schema.sql`, with `-- +goose Up` / `-- +goose Down`), embedded in the binary with `embed.FS` so the image stays a single static binary.
- Keep migrations running automatically on startup, inside `db.Open` / `db.OpenFile`, under the existing data-directory lock. Operators do nothing new.
- Adopt databases created by the old runner: a database with `schema_version` = 1 and no goose table is recorded as already at goose version 1 without re-running the DDL, and the legacy `schema_version` table is dropped afterwards.
- Keep refusing to start when the database is at a newer version than the binary knows about, as the current runner does.
- Version tracking moves from `schema_version` to goose's `goose_db_version` table. This changes the on-disk schema but needs no operator action. It is not reversible by downgrading to a pre-goose binary, which would no longer find `schema_version`.

## Capabilities

### New Capabilities

_None._

### Modified Capabilities

- `service-deployment`: adds requirements for the schema on the data volume: migrations are applied automatically at startup, databases created by earlier releases are upgraded in place, and a database newer than the binary is refused with a clear error. Today this behavior exists in code but is not specified. The existing "Persistent data volume" requirement is unchanged.

## Impact

- **Code:** `internal/db/db.go` (migration runner replaced), new `internal/db/migrations/*.sql`, `internal/db/db_test.go` (version checks read goose's table; new test for adopting a legacy database). Callers of `db.Open` / `db.OpenFile` (`internal/server/server.go` and the test helpers in `library`, `workspace`, `api` and `realtime`) keep the same signatures.
- **Dependencies:** adds `github.com/pressly/goose/v3` and its transitive dependencies to `go.mod`. No CGO; `modernc.org/sqlite` stays the driver.
- **Data:** existing `/data/circuitwb.db` files are upgraded in place on first start. A rollback to a pre-goose image after that upgrade is not supported; operators should back up the database file first, as `docs/deploy.md` will note.
- **Docs:** `docs/deploy.md` (upgrade and backup notes) and the README's development section (how to add a migration).

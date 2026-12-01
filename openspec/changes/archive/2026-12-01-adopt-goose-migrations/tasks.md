# Tasks

## 1. Dependency and migration files

- [x] 1.1 Add `github.com/pressly/goose/v3@v3.30.2` to `go.mod` and run `go mod tidy`; verify `CGO_ENABLED=0 go build ./...` succeeds and record the binary size before and after, plus the new modules in `go list -deps ./cmd/circuitwb`, in the PR description
- [x] 1.2 Create `internal/db/migrations/00001_initial_schema.sql` with the current DDL from the `migrations` slice copied unchanged under `-- +goose Up`, and `DROP TABLE` for `operations`, `wires`, `instances`, `component_types`, `workspaces` under `-- +goose Down`; verify that `diff` of the Up section against the old slice string shows only whitespace

## 2. Goose-based runner

- [x] 2.1 Embed `migrations/*.sql` in `internal/db` and replace the `migrations` slice and the body of `migrate()` with a `goose.NewProvider(goose.DialectSQLite3, ...)` provider using `WithDisableGlobalRegistry(true)`, calling `provider.Up` (design decisions 1, 2 and 5); verify that `TestOpenTwiceMigratesOnce`, updated to read the version from `goose_db_version` and compare it to the newest embedded file, passes, and that `go test ./...` passes for the `library`, `workspace`, `api` and `realtime` packages
- [x] 2.2 Before `Up`, call `provider.GetVersions` and return `database schema version %d is newer than this binary supports (%d)` when current > target (design decision 3); verify with a new test that writes version 999 into `goose_db_version`, expects that error from `OpenFile`, and checks that the file's bytes are unchanged
- [x] 2.3 Wrap a failed `Up` in an error that names the failed migration's version; verify with a test that runs the provider over an `fstest.MapFS` containing a valid `00001` and a broken `00002`, and asserts the error names version 2 and the database version stays 1

## 3. Adopting legacy databases

- [x] 3.1 Implement adoption in `migrate()` before the provider runs: check `sqlite_master` for `schema_version` and `goose_db_version`; when only `schema_version` exists, require its value to be 1, then in one transaction create goose's table via `database.NewStore(database.DialectSQLite3, "goose_db_version")`, insert versions 0 and 1, and drop `schema_version`; when both exist, drop `schema_version` (design decision 4); verify with a test that builds a legacy database (old DDL, `schema_version = 1`, one workspace row), opens it with `OpenFile`, and asserts the workspace is still there, `schema_version` is gone and goose reports version 1
- [x] 3.2 Add tests for the other adoption rows: a legacy database at `schema_version = 2` is refused with an error naming 2 and is left unchanged; a database with both tables (as left by an old binary started on an adopted volume) opens normally and loses `schema_version`; verify both tests pass

## 4. Documentation

- [x] 4.1 Update `docs/deploy.md` "Data, backups, upgrades": say to back up before upgrading across this release, and that rollback across it means restoring that backup and then starting the previous image; verify the backup command in the doc still runs against a local container
- [x] 4.2 Add "Adding a migration" to the README's Development section: create the next `internal/db/migrations/NNNNN_name.sql` with Up and Down sections (`goose -dir internal/db/migrations create -s name sql`), never edit a shipped file, and migrations run automatically on startup; verify by following the steps to create a throwaway `00002` locally, seeing it applied on `go run ./cmd/circuitwb`, then deleting it

## 5. Integration check

- [x] 5.1 Upgrade a real volume: start the image built from `main` with a named volume, create a workspace with a few edits, then rebuild from this branch and start it on the same volume; verify that the logs show the adoption and no errors, `/readyz` returns 200, and the workspace opens at its previous revision
- [x] 5.2 Run `go vet ./...` and `go test ./...`; verify both pass

## Workflow follow-up

- Review the PR, then archive with `openspec archive adopt-goose-migrations` so the new `service-deployment` requirements are merged into `openspec/specs/`.

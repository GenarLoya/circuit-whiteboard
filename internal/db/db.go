// Package db opens the SQLite database in the data directory, takes the
// single-instance lock and applies schema migrations.
package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// FileName is the database file inside the data directory.
const FileName = "circuitwb.db"

// ErrLocked is returned when another process holds the data directory.
var ErrLocked = errors.New("data directory is in use by another circuitwb process")

// DB wraps the SQL handle and the data-directory lock.
type DB struct {
	*sql.DB
	lock *os.File
}

// Open creates the data directory if needed, takes an exclusive lock on it,
// opens the database and migrates it to the latest schema.
func Open(ctx context.Context, dataDir string) (*DB, error) {
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return nil, fmt.Errorf("create data directory %s: %w", dataDir, err)
	}
	lock, err := os.OpenFile(filepath.Join(dataDir, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock file: %w", err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, fmt.Errorf("%w (%s)", ErrLocked, dataDir)
	}
	d, err := OpenFile(ctx, filepath.Join(dataDir, FileName))
	if err != nil {
		syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		lock.Close()
		return nil, err
	}
	d.lock = lock
	return d, nil
}

// OpenFile opens (and migrates) a database at an explicit path without taking
// the directory lock. Tests use it directly.
func OpenFile(ctx context.Context, path string) (*DB, error) {
	dsn := "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=synchronous(NORMAL)"
	sqldb, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	// SQLite allows one writer; a single connection keeps transactions simple
	// and avoids SQLITE_BUSY between our own goroutines.
	sqldb.SetMaxOpenConns(1)
	if err := sqldb.PingContext(ctx); err != nil {
		sqldb.Close()
		return nil, fmt.Errorf("open database %s: %w", path, err)
	}
	d := &DB{DB: sqldb}
	if err := d.migrate(ctx); err != nil {
		sqldb.Close()
		return nil, err
	}
	return d, nil
}

// Close closes the database and releases the directory lock.
func (d *DB) Close() error {
	err := d.DB.Close()
	if d.lock != nil {
		syscall.Flock(int(d.lock.Fd()), syscall.LOCK_UN)
		d.lock.Close()
		d.lock = nil
	}
	return err
}

// migrations are applied in order; index+1 is the schema version.
var migrations = []string{
	`CREATE TABLE workspaces (
		id          TEXT PRIMARY KEY,
		name        TEXT NOT NULL,
		description TEXT NOT NULL DEFAULT '',
		revision    INTEGER NOT NULL DEFAULT 0,
		created_at  TEXT NOT NULL,
		updated_at  TEXT NOT NULL
	);
	CREATE TABLE instances (
		workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
		id           TEXT NOT NULL,
		type_id      TEXT NOT NULL,
		designator   TEXT NOT NULL,
		x            REAL NOT NULL,
		y            REAL NOT NULL,
		rotation     INTEGER NOT NULL DEFAULT 0,
		props        TEXT NOT NULL DEFAULT '{}',
		last_rev     INTEGER NOT NULL,
		PRIMARY KEY (workspace_id, id)
	);
	CREATE INDEX instances_type ON instances(type_id);
	CREATE TABLE wires (
		workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
		id           TEXT NOT NULL,
		a_instance   TEXT NOT NULL,
		a_pin        TEXT NOT NULL,
		b_instance   TEXT NOT NULL,
		b_pin        TEXT NOT NULL,
		color        TEXT NOT NULL DEFAULT '',
		label        TEXT NOT NULL DEFAULT '',
		waypoints    TEXT NOT NULL DEFAULT '[]',
		last_rev     INTEGER NOT NULL,
		PRIMARY KEY (workspace_id, id)
	);
	CREATE TABLE component_types (
		id          TEXT PRIMARY KEY,
		definition  TEXT NOT NULL,
		created_at  TEXT NOT NULL,
		updated_at  TEXT NOT NULL
	);
	CREATE TABLE operations (
		workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
		revision     INTEGER NOT NULL,
		actor_name   TEXT NOT NULL,
		actor_kind   TEXT NOT NULL,
		at           TEXT NOT NULL,
		changes      TEXT NOT NULL,
		PRIMARY KEY (workspace_id, revision)
	);`,
}

func (d *DB) migrate(ctx context.Context) error {
	if _, err := d.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL)`); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	var v int
	err := d.QueryRowContext(ctx, `SELECT version FROM schema_version`).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		if _, err := d.ExecContext(ctx, `INSERT INTO schema_version (version) VALUES (0)`); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	} else if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	if v > len(migrations) {
		return fmt.Errorf("database schema version %d is newer than this binary supports (%d)", v, len(migrations))
	}
	for i := v; i < len(migrations); i++ {
		tx, err := d.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE schema_version SET version = ?`, i+1); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Ready checks that the database answers queries.
func (d *DB) Ready(ctx context.Context) error {
	var one int
	return d.QueryRowContext(ctx, `SELECT 1`).Scan(&one)
}

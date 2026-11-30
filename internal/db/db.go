// Package db opens the SQLite database in the data directory, takes the
// single-instance lock and applies schema migrations.
package db

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/database"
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
	if err := d.migrate(ctx, migrationsFS); err != nil {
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

//go:embed migrations/*.sql
var embedded embed.FS

// migrationsFS holds the schema migrations, one goose SQL file per version.
var migrationsFS = mustSub(embedded, "migrations")

func mustSub(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic(err)
	}
	return sub
}

const (
	gooseTable  = "goose_db_version"
	legacyTable = "schema_version"
)

// migrate brings the database to the newest migration in fsys. It adopts
// databases created by the pre-goose runner, refuses a database newer than
// fsys, and applies each pending migration in its own transaction.
func (d *DB) migrate(ctx context.Context, fsys fs.FS) error {
	if err := d.adoptLegacy(ctx); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, d.DB, fsys,
		goose.WithDisableGlobalRegistry(true),
	)
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	current, target, err := p.GetVersions(ctx)
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	if current > target {
		return fmt.Errorf("database schema version %d is newer than this binary supports (%d)", current, target)
	}
	results, err := p.Up(ctx)
	for _, r := range results {
		slog.Default().InfoContext(ctx, "applied migration",
			"version", r.Source.Version, "file", filepath.Base(r.Source.Path), "duration", r.Duration.String())
	}
	if err != nil {
		var pe *goose.PartialError
		if errors.As(err, &pe) {
			for _, r := range pe.Applied {
				slog.Default().InfoContext(ctx, "applied migration",
					"version", r.Source.Version, "file", filepath.Base(r.Source.Path), "duration", r.Duration.String())
			}
			return fmt.Errorf("migration %d: %w", pe.Failed.Source.Version, pe.Err)
		}
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

// adoptLegacy converts a database written by the pre-goose runner, which kept
// its version in a one-row schema_version table, into one goose recognises.
// Only version 1 was ever shipped by that runner.
func (d *DB) adoptLegacy(ctx context.Context) error {
	hasLegacy, err := d.tableExists(ctx, legacyTable)
	if err != nil || !hasLegacy {
		return err
	}
	hasGoose, err := d.tableExists(ctx, gooseTable)
	if err != nil {
		return err
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if !hasGoose {
		// A pre-goose binary started on an adopted database leaves an empty or
		// version-0 schema_version behind; only a real legacy database is adopted.
		var v int
		if err := tx.QueryRowContext(ctx, `SELECT version FROM `+legacyTable).Scan(&v); err != nil {
			return fmt.Errorf("read legacy schema version: %w", err)
		}
		if v != 1 {
			return fmt.Errorf("legacy schema version %d is not supported (expected 1)", v)
		}
		store, err := database.NewStore(database.DialectSQLite3, gooseTable)
		if err != nil {
			return err
		}
		if err := store.CreateVersionTable(ctx, tx); err != nil {
			return err
		}
		for _, v := range []int64{0, 1} {
			if err := store.Insert(ctx, tx, database.InsertRequest{Version: v}); err != nil {
				return err
			}
		}
		slog.Default().InfoContext(ctx, "adopted legacy database schema", "version", 1)
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE `+legacyTable); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *DB) tableExists(ctx context.Context, name string) (bool, error) {
	var n int
	err := d.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&n)
	return n > 0, err
}

// Ready checks that the database answers queries.
func (d *DB) Ready(ctx context.Context) error {
	var one int
	return d.QueryRowContext(ctx, `SELECT 1`).Scan(&one)
}

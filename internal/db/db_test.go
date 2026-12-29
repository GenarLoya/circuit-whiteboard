package db

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/pressly/goose/v3"
)

// latestEmbedded is the newest migration version shipped in the binary.
func latestEmbedded(t *testing.T) int64 {
	t.Helper()
	names, err := fs.Glob(migrationsFS, "*.sql")
	if err != nil || len(names) == 0 {
		t.Fatalf("no embedded migrations: %v", err)
	}
	last := names[len(names)-1]
	v, err := strconv.ParseInt(last[:strings.IndexByte(last, '_')], 10, 64)
	if err != nil {
		t.Fatalf("migration %s: %v", last, err)
	}
	return v
}

func gooseVersion(t *testing.T, q interface {
	QueryRow(string, ...any) *sql.Row
}) int64 {
	t.Helper()
	var v int64
	if err := q.QueryRow(`SELECT MAX(version_id) FROM ` + gooseTable + ` WHERE is_applied`).Scan(&v); err != nil {
		t.Fatalf("read goose version: %v", err)
	}
	return v
}

func hasTable(t *testing.T, d *DB, name string) bool {
	t.Helper()
	ok, err := d.tableExists(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

// rawOpen opens a database file with the same settings as OpenFile but
// without migrating it, to build fixtures the way older binaries left them.
func rawOpen(t *testing.T, path string) *sql.DB {
	t.Helper()
	sqldb, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)")
	if err != nil {
		t.Fatal(err)
	}
	sqldb.SetMaxOpenConns(1)
	return sqldb
}

// initialDDL is the schema the pre-goose runner created as its version 1.
func initialDDL(t *testing.T) string {
	t.Helper()
	b, err := fs.ReadFile(migrationsFS, "00001_initial_schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	return s[strings.Index(s, "-- +goose Up")+len("-- +goose Up") : strings.Index(s, "-- +goose Down")]
}

// legacyDB writes a database as the pre-goose runner left it, at the given
// schema_version, holding one workspace.
func legacyDB(t *testing.T, version int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "legacy.db")
	sqldb := rawOpen(t, path)
	defer sqldb.Close()
	for _, stmt := range []string{
		initialDDL(t),
		`CREATE TABLE schema_version (version INTEGER NOT NULL)`,
		`INSERT INTO schema_version (version) VALUES (` + strconv.Itoa(version) + `)`,
		`INSERT INTO workspaces (id, name, revision, created_at, updated_at) VALUES ('w1', 'Legacy', 7, 'now', 'now')`,
	} {
		if _, err := sqldb.Exec(stmt); err != nil {
			t.Fatalf("build legacy db: %v", err)
		}
	}
	return path
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestOpenTwiceMigratesOnce(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	want := latestEmbedded(t)
	for i := 0; i < 2; i++ {
		d, err := Open(ctx, dir)
		if err != nil {
			t.Fatalf("open #%d: %v", i+1, err)
		}
		if v := gooseVersion(t, d); v != want {
			t.Fatalf("open #%d: version = %d, want %d", i+1, v, want)
		}
		var n int
		if err := d.QueryRow(`SELECT count(*) FROM `+gooseTable+` WHERE version_id = ?`, want).Scan(&n); err != nil || n != 1 {
			t.Fatalf("open #%d: version %d recorded %d times, %v", i+1, want, n, err)
		}
		if hasTable(t, d, legacyTable) {
			t.Fatalf("open #%d: fresh database has %s", i+1, legacyTable)
		}
		if err := d.Ready(ctx); err != nil {
			t.Fatal(err)
		}
		d.Close()
	}
}

func TestNewerDatabaseRefused(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "t.db")
	d, err := OpenFile(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO ` + gooseTable + ` (version_id, is_applied) VALUES (999, 1)`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	before := readFile(t, path)

	_, err = OpenFile(ctx, path)
	want := "database schema version 999 is newer than this binary supports (" + strconv.FormatInt(latestEmbedded(t), 10) + ")"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
	if !bytes.Equal(before, readFile(t, path)) {
		t.Fatal("refused database was modified")
	}
}

func TestFailedMigrationRollsBack(t *testing.T) {
	ctx := context.Background()
	// Start unmigrated so the test doesn't depend on how many migrations ship.
	d := &DB{DB: rawOpen(t, filepath.Join(t.TempDir(), "t.db"))}
	defer d.Close()
	initial, err := fs.ReadFile(migrationsFS, "00001_initial_schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	broken := fstest.MapFS{
		"00001_initial_schema.sql": {Data: initial},
		"00002_broken.sql": {Data: []byte("-- +goose Up\n" +
			"CREATE TABLE half_done (id TEXT);\n" +
			"CREATE TABLE oops (;\n")},
	}
	err = d.migrate(ctx, broken)
	if err == nil || !strings.HasPrefix(err.Error(), "migration 2: ") {
		t.Fatalf("err = %v, want it to name migration 2", err)
	}
	if v := gooseVersion(t, d); v != 1 {
		t.Fatalf("version = %d after failed migration, want 1", v)
	}
	if hasTable(t, d, "half_done") {
		t.Fatal("failed migration was not rolled back")
	}
}

func TestLegacyDatabaseAdopted(t *testing.T) {
	ctx := context.Background()
	path := legacyDB(t, 1)
	d, err := OpenFile(ctx, path)
	if err != nil {
		t.Fatalf("open legacy db: %v", err)
	}
	defer d.Close()
	var name string
	var rev int
	if err := d.QueryRow(`SELECT name, revision FROM workspaces WHERE id = 'w1'`).Scan(&name, &rev); err != nil || name != "Legacy" || rev != 7 {
		t.Fatalf("workspace after adoption = %q rev %d, %v", name, rev, err)
	}
	if hasTable(t, d, legacyTable) {
		t.Fatalf("%s still present after adoption", legacyTable)
	}
	if v := gooseVersion(t, d); v != latestEmbedded(t) {
		t.Fatalf("version = %d, want %d", v, latestEmbedded(t))
	}
	var n int
	if err := d.QueryRow(`SELECT count(*) FROM ` + gooseTable + ` WHERE version_id = 1`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("version 1 recorded %d times, %v", n, err)
	}
}

func TestUnknownLegacyVersionRefused(t *testing.T) {
	path := legacyDB(t, 2)
	before := readFile(t, path)
	_, err := OpenFile(context.Background(), path)
	if err == nil || !strings.Contains(err.Error(), "legacy schema version 2") {
		t.Fatalf("err = %v, want it to name legacy version 2", err)
	}
	if !bytes.Equal(before, readFile(t, path)) {
		t.Fatal("refused legacy database was modified")
	}
}

func TestLeftoverLegacyTableDropped(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "t.db")
	d, err := OpenFile(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	// What a pre-goose binary leaves when started on an adopted database:
	// it creates schema_version at 0, then fails on its first CREATE TABLE.
	sqldb := rawOpen(t, path)
	for _, stmt := range []string{
		`CREATE TABLE schema_version (version INTEGER NOT NULL)`,
		`INSERT INTO schema_version (version) VALUES (0)`,
	} {
		if _, err := sqldb.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	sqldb.Close()

	d, err = OpenFile(ctx, path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer d.Close()
	if hasTable(t, d, legacyTable) {
		t.Fatalf("%s not dropped", legacyTable)
	}
	if v := gooseVersion(t, d); v != latestEmbedded(t) {
		t.Fatalf("version = %d", v)
	}
}

func TestSecondInstanceLocked(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	d, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := Open(ctx, dir); !errors.Is(err, ErrLocked) {
		t.Fatalf("want ErrLocked, got %v", err)
	}
}

// The breadboard migration must leave existing schematics intact both ways.
func TestBreadboardMigrationUpAndDown(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "t.db")
	raw := rawOpen(t, path)
	defer raw.Close()
	d := &DB{DB: raw}
	initial, err := fs.ReadFile(migrationsFS, "00001_initial_schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.migrate(ctx, fstest.MapFS{"00001_initial_schema.sql": {Data: initial}}); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`INSERT INTO workspaces (id, name, revision, created_at, updated_at) VALUES ('w1', 'Old', 3, 'now', 'now')`,
		`INSERT INTO instances (workspace_id, id, type_id, designator, x, y, last_rev) VALUES ('w1', 'c1', 'led', 'D1', 20, 40, 2)`,
		`INSERT INTO wires (workspace_id, id, a_instance, a_pin, b_instance, b_pin, last_rev) VALUES ('w1', 'x1', 'c1', 'A', 'c1', 'K', 3)`,
	} {
		if _, err := raw.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	intact := func(when string) {
		t.Helper()
		var name, des, pin string
		var rev int
		err := raw.QueryRow(`SELECT w.name, w.revision, i.designator, r.b_pin FROM workspaces w
			JOIN instances i ON i.workspace_id = w.id JOIN wires r ON r.workspace_id = w.id`).Scan(&name, &rev, &des, &pin)
		if err != nil || name != "Old" || rev != 3 || des != "D1" || pin != "K" {
			t.Fatalf("%s: %q rev %d %s %s, %v", when, name, rev, des, pin, err)
		}
	}
	if err := d.migrate(ctx, migrationsFS); err != nil {
		t.Fatal(err)
	}
	intact("after up")
	var tip, slack float64
	if err := raw.QueryRow(`SELECT tip_mm, slack_mm FROM workspaces`).Scan(&tip, &slack); err != nil || tip != 7 || slack != 3 {
		t.Fatalf("defaults: tip %g slack %g, %v", tip, slack, err)
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, raw, migrationsFS, goose.WithDisableGlobalRegistry(true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 1); err != nil {
		t.Fatal(err)
	}
	intact("after down")
	if hasTable(t, d, "cables") {
		t.Fatal("cables table survived the down migration")
	}
}

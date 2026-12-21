package migrate

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// fakeDB stands in for PostgreSQL: it records every statement, keeps the
// versions a transaction inserts until it commits, and fails any statement
// that contains failOn.
type fakeDB struct {
	applied map[int64]bool
	log     []string
	failOn  string
}

func newFakeDB() *fakeDB { return &fakeDB{applied: map[int64]bool{}} }

func (d *fakeDB) Begin(context.Context) (pgx.Tx, error) {
	d.log = append(d.log, "BEGIN")
	return &fakeTx{db: d}, nil
}

// fakeTx implements the pgx.Tx methods apply uses; the embedded nil pgx.Tx
// makes any other method panic, so the test notices if apply starts using one.
type fakeTx struct {
	pgx.Tx
	db      *fakeDB
	pending []int64
	ended   bool
}

func (t *fakeTx) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	t.db.log = append(t.db.log, sql)
	if t.db.failOn != "" && strings.Contains(sql, t.db.failOn) {
		return pgconn.CommandTag{}, errors.New("statement failed")
	}
	if strings.HasPrefix(sql, "INSERT INTO") {
		t.pending = append(t.pending, args[0].(int64))
	}
	return pgconn.CommandTag{}, nil
}

func (t *fakeTx) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	t.db.log = append(t.db.log, sql)
	return fakeRow{done: t.db.applied[args[0].(int64)]}
}

func (t *fakeTx) Commit(context.Context) error {
	t.db.log = append(t.db.log, "COMMIT")
	for _, v := range t.pending {
		t.db.applied[v] = true
	}
	t.ended = true
	return nil
}

func (t *fakeTx) Rollback(context.Context) error {
	if !t.ended {
		t.db.log = append(t.db.log, "ROLLBACK")
		t.ended = true
	}
	return nil
}

type fakeRow struct{ done bool }

func (r fakeRow) Scan(dest ...any) error {
	*dest[0].(*bool) = r.done
	return nil
}

// files returns an in-memory set of migration files.
func files(names ...string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for _, n := range names {
		fsys[n] = &fstest.MapFile{Data: []byte("-- " + n)}
	}
	return fsys
}

func TestUpAppliesInVersionOrder(t *testing.T) {
	db := newFakeDB()
	n, err := Up(context.Background(), db, "rounds", files("10_c.up.sql", "0002_b.up.sql", "0001_a.up.sql"))
	if err != nil || n != 3 {
		t.Fatalf("Up = %d, %v", n, err)
	}
	var ran []string
	for _, s := range db.log {
		if strings.HasPrefix(s, "-- ") {
			ran = append(ran, s)
		}
	}
	want := []string{"-- 0001_a.up.sql", "-- 0002_b.up.sql", "-- 10_c.up.sql"}
	if !slices.Equal(ran, want) {
		t.Fatalf("ran %v, want %v", ran, want)
	}
	if !db.applied[1] || !db.applied[2] || !db.applied[10] {
		t.Fatalf("applied = %v", db.applied)
	}
}

func TestUpTransactionShape(t *testing.T) {
	db := newFakeDB()
	if _, err := Up(context.Background(), db, "rounds", files("0001_a.up.sql")); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"BEGIN",
		"SELECT pg_advisory_xact_lock($1)",
		`CREATE TABLE IF NOT EXISTS "rounds"."schema_migrations" (version bigint PRIMARY KEY)`,
		`SELECT EXISTS (SELECT 1 FROM "rounds"."schema_migrations" WHERE version = $1)`,
		"-- 0001_a.up.sql",
		`INSERT INTO "rounds"."schema_migrations" (version) VALUES ($1)`,
		"COMMIT",
	}
	if !slices.Equal(db.log, want) {
		t.Fatalf("statements:\n%s\nwant:\n%s", strings.Join(db.log, "\n"), strings.Join(want, "\n"))
	}
}

func TestUpSkipsAppliedMigrations(t *testing.T) {
	db := newFakeDB()
	fsys := files("0001_a.up.sql", "0002_b.up.sql")
	if _, err := Up(context.Background(), db, "rounds", fsys); err != nil {
		t.Fatal(err)
	}
	db.log = nil
	n, err := Up(context.Background(), db, "rounds", fsys)
	if err != nil || n != 0 {
		t.Fatalf("second Up = %d, %v", n, err)
	}
	for _, s := range db.log {
		if strings.HasPrefix(s, "-- ") || strings.HasPrefix(s, "INSERT") || s == "COMMIT" {
			t.Fatalf("second Up ran %q", s)
		}
	}
}

func TestUpStopsAtAFailingMigration(t *testing.T) {
	db := newFakeDB()
	db.failOn = "-- 0002_b.up.sql"
	n, err := Up(context.Background(), db, "rounds", files("0001_a.up.sql", "0002_b.up.sql", "0003_c.up.sql"))
	if err == nil || !strings.Contains(err.Error(), "0002_b.up.sql") {
		t.Fatalf("err = %v", err)
	}
	if n != 1 || !db.applied[1] || db.applied[2] || db.applied[3] {
		t.Fatalf("n = %d, applied = %v", n, db.applied)
	}
	if db.log[len(db.log)-1] != "ROLLBACK" || slices.Contains(db.log, "-- 0003_c.up.sql") {
		t.Fatalf("statements after the failure: %v", db.log)
	}
}

func TestUpRejectsBadSchemaNames(t *testing.T) {
	for _, s := range []string{"", "Rounds", "1rounds", `rounds"; DROP`, "rounds.x", "rö"} {
		db := newFakeDB()
		if _, err := Up(context.Background(), db, s, files("0001_a.up.sql")); err == nil {
			t.Errorf("schema %q accepted", s)
		}
		if len(db.log) != 0 {
			t.Errorf("schema %q reached the database", s)
		}
	}
}

func TestLoadRejects(t *testing.T) {
	cases := map[string]fstest.MapFS{
		"no files":        files(),
		"only down":       files("0001_a.down.sql"),
		"no name":         files("0001_.up.sql"),
		"no underscore":   files("0001.up.sql"),
		"letters":         files("00a1_x.up.sql"),
		"sign":            files("+1_x.up.sql"),
		"zero":            files("0000_x.up.sql"),
		"same version":    files("1_a.up.sql", "0001_b.up.sql"),
		"version too big": files("99999999999999999999_x.up.sql"),
	}
	for name, fsys := range cases {
		if _, err := load(fsys); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestLoadIgnoresOtherFiles(t *testing.T) {
	ms, err := load(files("0001_a.up.sql", "0001_a.down.sql", "README.md"))
	if err != nil || len(ms) != 1 || ms[0].version != 1 || ms[0].sql != "-- 0001_a.up.sql" {
		t.Fatalf("load = %+v, %v", ms, err)
	}
}

func TestParseVersion(t *testing.T) {
	for file, want := range map[string]int64{"0001_init.up.sql": 1, "12_add_index.up.sql": 12, "7_a_b.up.sql": 7} {
		if got, ok := parseVersion(file); !ok || got != want {
			t.Errorf("parseVersion(%q) = %d, %v; want %d", file, got, ok, want)
		}
	}
}

// TestLockKey pins the keys of the three schemas. The expected values are
// FNV-1a 64 of "anon-fb-service/migrate/<schema>", computed with a separate
// Python implementation.
func TestLockKey(t *testing.T) {
	want := map[string]int64{
		"rounds":      0x33a6a298f927d966,
		"enrollment":  0x7287d59e5f7926e3,
		"submissions": 0x129e8843ccca5b94,
	}
	for schema, key := range want {
		if got := lockKey(schema); got != key {
			t.Errorf("lockKey(%q) = %#x, want %#x", schema, got, key)
		}
	}
}

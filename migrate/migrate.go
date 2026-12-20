// Package migrate applies a service's embedded SQL migrations to the schema
// the service owns, each time the service starts. Each service migrates only
// its own schema, as its own database role.
//
// A migration is a file named NNNN_name.up.sql: a positive version number, an
// underscore, a name and the suffix. Versions run in numeric order. There are
// no down migrations.
package migrate

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Beginner starts a transaction. *pgxpool.Pool implements it.
type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// schemaName is the form of the schema names Up accepts: plain lower case
// identifiers, such as enrollment, rounds or submissions.
var schemaName = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

// migration is one NNNN_name.up.sql file.
type migration struct {
	version int64
	name    string
	sql     string
}

// Up applies, in version order, every migration in files that schema has not
// applied yet, and returns how many it applied.
//
// Each migration runs in its own transaction, together with the row that
// records it in <schema>.schema_migrations, under an advisory lock held until
// that transaction ends. Two instances starting at once therefore apply each
// migration exactly once, and a failing migration leaves no trace: Up stops
// there and returns the error.
func Up(ctx context.Context, db Beginner, schema string, files fs.FS) (int, error) {
	if !schemaName.MatchString(schema) {
		return 0, fmt.Errorf("migrate: invalid schema name %q", schema)
	}
	ms, err := load(files)
	if err != nil {
		return 0, err
	}
	applied := 0
	for _, m := range ms {
		done, err := apply(ctx, db, schema, m)
		if err != nil {
			return applied, fmt.Errorf("migrate: %s: %w", m.name, err)
		}
		if done {
			applied++
		}
	}
	return applied, nil
}

// apply runs one migration unless schema_migrations already records it, and
// reports whether it ran.
func apply(ctx context.Context, db Beginner, schema string, m migration) (bool, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }() // does nothing once committed

	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", lockKey(schema)); err != nil {
		return false, err
	}
	table := pgx.Identifier{schema, "schema_migrations"}.Sanitize()
	if _, err := tx.Exec(ctx, "CREATE TABLE IF NOT EXISTS "+table+" (version bigint PRIMARY KEY)"); err != nil {
		return false, err
	}
	var done bool
	query := "SELECT EXISTS (SELECT 1 FROM " + table + " WHERE version = $1)" //nolint:gosec // table is a checked, quoted identifier
	if err := tx.QueryRow(ctx, query, m.version).Scan(&done); err != nil {
		return false, err
	}
	if done {
		return false, nil
	}
	// With no arguments, pgx sends the file as one simple query, so a file
	// may hold several statements.
	if _, err := tx.Exec(ctx, m.sql); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO "+table+" (version) VALUES ($1)", m.version); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

// lockKey returns the advisory lock key that serializes migrations of one
// schema: the 64-bit FNV-1a hash of a fixed prefix and the schema name.
func lockKey(schema string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("anon-fb-service/migrate/" + schema))
	return int64(h.Sum64()) //nolint:gosec // every 64-bit pattern is a valid lock key
}

// load reads the NNNN_name.up.sql files at the root of files, sorted by
// version. It refuses a misnamed file, two files with one version, and an
// empty set, which would mean a wrong embed pattern.
func load(files fs.FS) ([]migration, error) {
	names, err := fs.Glob(files, "*.up.sql")
	if err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if len(names) == 0 {
		return nil, errors.New("migrate: no NNNN_name.up.sql files")
	}
	ms := make([]migration, 0, len(names))
	for _, name := range names {
		v, ok := parseVersion(name)
		if !ok {
			return nil, fmt.Errorf("migrate: %s is not named NNNN_name.up.sql", name)
		}
		b, err := fs.ReadFile(files, name)
		if err != nil {
			return nil, fmt.Errorf("migrate: %w", err)
		}
		ms = append(ms, migration{version: v, name: name, sql: string(b)})
	}
	slices.SortFunc(ms, func(a, b migration) int { return cmp.Compare(a.version, b.version) })
	for i := 1; i < len(ms); i++ {
		if ms[i].version == ms[i-1].version {
			return nil, fmt.Errorf("migrate: %s and %s have the same version", ms[i-1].name, ms[i].name)
		}
	}
	return ms, nil
}

// parseVersion returns the version of a file named NNNN_name.up.sql: ASCII
// digits, an underscore, a non-empty name and the suffix. The version must be
// positive.
func parseVersion(file string) (int64, bool) {
	base, ok := strings.CutSuffix(file, ".up.sql")
	if !ok {
		return 0, false
	}
	digits, name, ok := strings.Cut(base, "_")
	if !ok || digits == "" || name == "" {
		return 0, false
	}
	for _, c := range digits {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	v, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || v <= 0 {
		return 0, false
	}
	return v, true
}

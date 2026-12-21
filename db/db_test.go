package db

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/radix54/anon-fb-service/secret"
)

// passwordFile writes password to a new file and returns its path.
func passwordFile(t *testing.T, password string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "db_password")
	if err := os.WriteFile(path, []byte(password), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPoolConfig(t *testing.T) {
	c := Config{Host: "postgres", Name: "apocm", User: "round_svc", PasswordFile: passwordFile(t, "s3cret-pw\n")}
	pc, err := poolConfig(c)
	if err != nil {
		t.Fatal(err)
	}
	cc := pc.ConnConfig
	if cc.Host != "postgres" || cc.Port != 5432 || cc.Database != "apocm" || cc.User != "round_svc" {
		t.Fatalf("config = %s:%d/%s as %s", cc.Host, cc.Port, cc.Database, cc.User)
	}
	if cc.Password != "s3cret-pw" {
		t.Fatalf("password = %q", cc.Password)
	}
	if cc.TLSConfig != nil || len(cc.Fallbacks) != 0 {
		t.Fatal("connection may try TLS or fall back to other settings")
	}
	if strings.Contains(pc.ConnString(), "s3cret") {
		t.Fatal("the connection string holds the password")
	}
}

func TestPoolConfigPortAndEscaping(t *testing.T) {
	c := Config{Host: "db.internal", Port: 6543, Name: "a/b?c", User: "us er@x", PasswordFile: passwordFile(t, "p")}
	pc, err := poolConfig(c)
	if err != nil {
		t.Fatal(err)
	}
	cc := pc.ConnConfig
	if cc.Port != 6543 || cc.Database != "a/b?c" || cc.User != "us er@x" {
		t.Fatalf("config = %d/%s as %s", cc.Port, cc.Database, cc.User)
	}
}

func TestPoolConfigRejects(t *testing.T) {
	pw := passwordFile(t, "p")
	for _, c := range []Config{
		{Name: "apocm", User: "u", PasswordFile: pw},
		{Host: "h", User: "u", PasswordFile: pw},
		{Host: "h", Name: "apocm", PasswordFile: pw},
	} {
		if _, err := poolConfig(c); !errors.Is(err, ErrConfig) {
			t.Errorf("%+v: err = %v, want ErrConfig", c, err)
		}
	}
	empty := Config{Host: "h", Name: "apocm", User: "u", PasswordFile: passwordFile(t, "")}
	if _, err := poolConfig(empty); !errors.Is(err, secret.ErrEmpty) {
		t.Errorf("empty password: err = %v, want secret.ErrEmpty", err)
	}
	missing := Config{Host: "h", Name: "apocm", User: "u", PasswordFile: filepath.Join(t.TempDir(), "absent")}
	if _, err := poolConfig(missing); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing password file: err = %v", err)
	}
}

func TestSQLState(t *testing.T) {
	wrapped := fmt.Errorf("insert: %w", &pgconn.PgError{Code: UniqueViolation})
	if got := SQLState(wrapped); got != UniqueViolation {
		t.Fatalf("SQLState = %q, want %q", got, UniqueViolation)
	}
	if got := SQLState(errors.New("other")); got != "" {
		t.Fatalf("SQLState of a plain error = %q", got)
	}
	if got := SQLState(nil); got != "" {
		t.Fatalf("SQLState(nil) = %q", got)
	}
}

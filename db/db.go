// Package db opens a service's connection pool to its PostgreSQL database and
// names the database errors the services act on.
package db

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/radix54/anon-fb-service/secret"
)

// SQLSTATE codes of the constraint violations that the services expect and
// turn into protocol errors.
const (
	UniqueViolation     = "23505" // a repeated key or staging digest
	ForeignKeyViolation = "23503" // a staged record for a round whose key is gone
	ExclusionViolation  = "23P01" // two rounds whose intervals overlap (D24)
)

// ErrConfig means a required connection setting is empty.
var ErrConfig = errors.New("db: host, database name and user are required")

// Config says where the database is and which role the service connects as.
// The password is read from PasswordFile, a Docker secret: it never passes
// through the environment or a connection string.
type Config struct {
	Host         string // e.g. postgres
	Port         int    // 5432 if zero
	Name         string // the database, e.g. apocm
	User         string // the service's own role, e.g. round_svc
	PasswordFile string // the Docker secret with the role's password
}

// Open reads the password, creates a pool and checks that the database
// answers. The connection is plain TCP: the database is reachable only on the
// internal Compose network, like the services behind Caddy.
func Open(ctx context.Context, c Config) (*pgxpool.Pool, error) {
	pc, err := poolConfig(c)
	if err != nil {
		return nil, err
	}
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		return nil, fmt.Errorf("db: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("db: ping: %w", err)
	}
	return pool, nil
}

// poolConfig builds the pool configuration without connecting. Every setting
// is in a URL whose parts net/url escapes, and the password is set afterwards,
// so it never appears in the connection string.
func poolConfig(c Config) (*pgxpool.Config, error) {
	if c.Host == "" || c.Name == "" || c.User == "" {
		return nil, ErrConfig
	}
	port := c.Port
	if port == 0 {
		port = 5432
	}
	password, err := secret.ReadPassword(c.PasswordFile)
	if err != nil {
		return nil, err
	}
	u := url.URL{
		Scheme:   "postgres",
		User:     url.User(c.User),
		Host:     net.JoinHostPort(c.Host, strconv.Itoa(port)),
		Path:     "/" + c.Name,
		RawQuery: "sslmode=disable",
	}
	pc, err := pgxpool.ParseConfig(u.String())
	if err != nil {
		return nil, fmt.Errorf("db: %w", err)
	}
	pc.ConnConfig.Password = password
	return pc, nil
}

// SQLState returns the SQLSTATE code of the PostgreSQL error in err's chain,
// or "" if err holds none.
func SQLState(err error) string {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		return pgErr.Code
	}
	return ""
}

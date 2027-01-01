// Package pgtest starts a disposable PostgreSQL for integration tests.
package pgtest

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

// Image is the oldest PostgreSQL version supported.
const Image = "postgres:16-alpine"

// ExternalEnv names an existing server (e.g. RDS or Cloud SQL) to use instead of containers: each
// test gets a new database there, dropped when it ends. The user needs CREATEDB and CREATEROLE.
const ExternalEnv = "CLOUDMINATI_TEST_DATABASE_URL"

// External reports whether the tests run against the server in ExternalEnv.
func External() bool { return os.Getenv(ExternalEnv) != "" }

// URL starts a container for the test, or creates a database on the external server, and returns
// its connection string.
func URL(t testing.TB) string {
	t.Helper()
	if External() {
		u, err := NewDatabase(t.Context(), "t")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { DropDatabase(t, u) })
		return u
	}
	c, url, err := run(context.Background())
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatal(err)
	}
	return url
}

// Start starts a container that lives until the test binary exits, for sharing between tests. With
// ExternalEnv it returns the external server's URL.
func Start(ctx context.Context) (string, error) {
	if External() {
		return os.Getenv(ExternalEnv), nil
	}
	_, url, err := run(ctx)
	return url, err
}

// NewDatabase creates an empty database with a random name on the external server.
func NewDatabase(ctx context.Context, prefix string, opts ...string) (string, error) {
	base := os.Getenv(ExternalEnv)
	name := prefix + "_" + strings.ToLower(rand.Text()[:12])
	conn, err := pgx.Connect(ctx, base)
	if err != nil {
		return "", err
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+name+" "+strings.Join(opts, " ")); err != nil {
		return "", fmt.Errorf("create database %s: %w", name, err)
	}
	return WithDatabase(base, name), nil
}

// DropDatabase drops the database of dsn on the external server, closing its sessions.
func DropDatabase(t testing.TB, dsn string) {
	u, err := url.Parse(dsn)
	if err != nil {
		t.Error(err)
		return
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, os.Getenv(ExternalEnv))
	if err != nil {
		t.Error(err)
		return
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, "DROP DATABASE IF EXISTS "+strings.TrimPrefix(u.Path, "/")+" WITH (FORCE)"); err != nil {
		t.Errorf("drop test database: %v", err)
	}
}

// WithDatabase returns raw pointing to the database name.
func WithDatabase(raw, name string) string {
	u, err := url.Parse(raw)
	if err != nil {
		panic(err)
	}
	u.Path = "/" + name
	return u.String()
}

func run(ctx context.Context) (*postgres.PostgresContainer, string, error) {
	c, err := postgres.Run(ctx, Image,
		postgres.WithDatabase("cloudminati"),
		postgres.WithUsername("cloudminati"),
		postgres.WithPassword(rand.Text()),
		postgres.BasicWaitStrategies(),
	)
	if err != nil {
		return c, "", fmt.Errorf("start postgres: %w", err)
	}
	url, err := c.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		return c, "", fmt.Errorf("postgres connection string: %w", err)
	}
	return c, url, nil
}

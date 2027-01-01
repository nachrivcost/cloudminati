// Package dbtest gives each test its own migrated database, cloned from a template in a container
// shared by the whole test binary.
package dbtest

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/db"
	"github.com/nachrivcost/cloudminati/internal/pgtest"
)

var (
	once     sync.Once
	baseURL  string
	template = "cloudminati_template"
	initErr  error
	seq      atomic.Int64
)

func setup(ctx context.Context) (string, error) {
	base, err := pgtest.Start(ctx)
	if err != nil {
		return "", err
	}
	conn, err := pgx.Connect(ctx, base)
	if err != nil {
		return "", err
	}
	defer func() { _ = conn.Close(ctx) }()
	if pgtest.External() {
		// Left behind on the external server: there is no hook at the end of the test binary.
		u, err := pgtest.NewDatabase(ctx, "cmtpl")
		if err != nil {
			return "", err
		}
		template = strings.TrimPrefix(must(url.Parse(u)).Path, "/")
	} else if _, err := conn.Exec(ctx, "CREATE DATABASE "+template); err != nil {
		return "", err
	}
	sqlDB, err := db.Open(ctx, pgtest.WithDatabase(base, template))
	if err != nil {
		return "", err
	}
	defer func() { _ = sqlDB.Close() }()
	if err := db.Migrate(ctx, sqlDB, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		return "", fmt.Errorf("migrate template: %w", err)
	}
	return base, nil
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// URL returns the connection string of a new, fully migrated database for this test.
func URL(t testing.TB) string {
	t.Helper()
	ctx := context.Background()
	once.Do(func() { baseURL, initErr = setup(ctx) })
	if initErr != nil {
		t.Fatal(initErr)
	}
	name := fmt.Sprintf("%s_%d", template, seq.Add(1))
	conn, err := pgx.Connect(ctx, baseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, fmt.Sprintf("CREATE DATABASE %s TEMPLATE %s", name, template)); err != nil {
		t.Fatal(err)
	}
	dsn := pgtest.WithDatabase(baseURL, name)
	if pgtest.External() {
		t.Cleanup(func() { pgtest.DropDatabase(t, dsn) })
	}
	return dsn
}

// Pool returns a pool on a new, fully migrated database for this test.
func Pool(t testing.TB) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), URL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

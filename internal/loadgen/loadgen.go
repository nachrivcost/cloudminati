// Package loadgen fills a PostgreSQL schema with the reference volume, reproducibly
// from a seed, for the load tests.
package loadgen

import (
	"context"
	_ "embed"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/errgroup"
)

//go:embed schema.sql
var schemaSQL string

//go:embed constraints.sql
var constraintsSQL string

// Reference volume at Scale 1.
const (
	RefClients          = 500
	RefAccounts         = 5000
	RefActiveResources  = 1_000_000
	RefDeletedResources = 3_000_000
	RefHostInventories  = 8_000
	RefImages           = 12_000
	RefPackages         = 40_000
)

// Tables lists the generated tables in load order.
var Tables = []string{
	"normalized_types", "clients", "projects", "cloud_accounts",
	"resources", "resource_ips", "resource_fqdns",
	"images", "software_packages", "inventories", "inventory_items",
}

// Options configures a run.
type Options struct {
	Schema string
	// Scale multiplies every reference count; 0.001 gives a database for unit tests.
	Scale float64
	Seed  uint64
	// Reset drops the schema first. Without it an existing schema is an error.
	Reset bool
	Log   *slog.Logger
}

// Stats are the row counts per table.
type Stats map[string]int64

func scaled(ref int, scale float64) int { return max(1, int(math.Round(float64(ref)*scale))) }

// Generate creates the schema and loads it. The same Seed and Scale always produce the same rows.
func Generate(ctx context.Context, pool *pgxpool.Pool, opts Options) (Stats, error) {
	if opts.Schema == "" {
		opts.Schema = "loadtest"
	}
	if opts.Scale <= 0 {
		opts.Scale = 1
	}
	if opts.Log == nil {
		opts.Log = slog.New(slog.DiscardHandler)
	}
	schema := pgx.Identifier{opts.Schema}.Sanitize()

	if opts.Reset {
		if _, err := pool.Exec(ctx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE"); err != nil {
			return nil, err
		}
	}
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		return nil, fmt.Errorf("create schema %s (use reset to replace it): %w", opts.Schema, err)
	}
	if err := execIn(ctx, pool, schema, schemaSQL); err != nil {
		return nil, fmt.Errorf("create tables: %w", err)
	}

	g := newGenerator(opts)
	steps := []struct {
		name string
		run  func(context.Context, *pgxpool.Pool) error
	}{
		{"hierarchy", g.copyHierarchy},
		{"resources, IPs and FQDNs", g.copyResources},
		{"images and packages", g.copyCatalogs},
		{"inventories", g.copyInventories},
	}
	for _, s := range steps {
		start := time.Now()
		if err := s.run(ctx, pool); err != nil {
			return nil, fmt.Errorf("%s: %w", s.name, err)
		}
		opts.Log.Info("loaded", "step", s.name, "duration", time.Since(start).Round(time.Millisecond))
	}

	start := time.Now()
	if err := execIn(ctx, pool, schema, constraintsSQL); err != nil {
		return nil, fmt.Errorf("add constraints: %w", err)
	}
	if err := execIn(ctx, pool, schema, "ANALYZE"); err != nil {
		return nil, err
	}
	opts.Log.Info("constraints validated", "duration", time.Since(start).Round(time.Millisecond))
	return Count(ctx, pool, opts.Schema)
}

// execIn runs sql with the schema first in the search path.
func execIn(ctx context.Context, pool *pgxpool.Pool, schema, sql string) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SET LOCAL search_path TO "+schema); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, sql); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Count returns the rows of every generated table.
func Count(ctx context.Context, pool *pgxpool.Pool, schema string) (Stats, error) {
	st := Stats{}
	for _, t := range Tables {
		var n int64
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM "+pgx.Identifier{schema, t}.Sanitize()).Scan(&n); err != nil {
			return nil, err
		}
		st[t] = n
	}
	return st, nil
}

// Checksums hashes the content of every table in a fixed order. For small scales only: it
// aggregates whole tables in memory.
func Checksums(ctx context.Context, pool *pgxpool.Pool, schema string) (map[string]string, error) {
	out := map[string]string{}
	for _, t := range Tables {
		id := pgx.Identifier{schema, t}.Sanitize()
		q := fmt.Sprintf("SELECT md5(coalesce(string_agg(x::text, E'\\n' ORDER BY x::text), '')) FROM %s x", id)
		var sum string
		if err := pool.QueryRow(ctx, q).Scan(&sum); err != nil {
			return nil, fmt.Errorf("%s: %w", t, err)
		}
		out[t] = sum
	}
	return out, nil
}

// stream is one COPY target fed by a channel.
type stream struct {
	table string
	cols  []string
	ch    chan []any
}

func newStream(table string, cols ...string) *stream {
	return &stream{table: table, cols: cols, ch: make(chan []any, 4096)}
}

type chanSource struct {
	ch  <-chan []any
	row []any
}

func (s *chanSource) Next() bool {
	r, ok := <-s.ch
	s.row = r
	return ok
}
func (s *chanSource) Values() ([]any, error) { return s.row, nil }
func (s *chanSource) Err() error             { return nil }

// copyStreams runs produce once and COPYs each stream through its own connection concurrently.
// A single producer keeps the output deterministic.
func (g *generator) copyStreams(ctx context.Context, pool *pgxpool.Pool, produce func(send func(*stream, ...any) error) error, streams ...*stream) error {
	eg, ctx := errgroup.WithContext(ctx)
	for _, s := range streams {
		eg.Go(func() error {
			conn, err := pool.Acquire(ctx)
			if err != nil {
				return err
			}
			defer conn.Release()
			_, err = conn.CopyFrom(ctx, pgx.Identifier{g.opts.Schema, s.table}, s.cols, &chanSource{ch: s.ch})
			if err != nil {
				// Drain so the producer is not blocked on a dead consumer.
				for range s.ch {
				}
				return fmt.Errorf("copy %s: %w", s.table, err)
			}
			return nil
		})
	}
	eg.Go(func() error {
		defer func() {
			for _, s := range streams {
				close(s.ch)
			}
		}()
		return produce(func(s *stream, row ...any) error {
			select {
			case s.ch <- row:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	})
	return eg.Wait()
}

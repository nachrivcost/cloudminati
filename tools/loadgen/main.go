// Command loadgen fills a schema with the reference volume. It is a test tool and
// is not shipped in the images.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/loadgen"
)

func main() {
	url := flag.String("database-url", os.Getenv("CLOUDMINATI_DATABASE_URL"), "PostgreSQL URL (env CLOUDMINATI_DATABASE_URL)")
	schema := flag.String("schema", "loadtest", "schema to create")
	scale := flag.Float64("scale", 1, "fraction of the reference volume")
	seed := flag.Uint64("seed", 1, "random seed; the same seed and scale give the same data")
	reset := flag.Bool("reset", false, "drop the schema if it exists")
	flag.Parse()
	if *url == "" {
		fmt.Fprintln(os.Stderr, "loadgen: -database-url or CLOUDMINATI_DATABASE_URL is required")
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

	pool, err := pgxpool.New(ctx, *url)
	if err != nil {
		log.Error("connect", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	start := time.Now()
	st, err := loadgen.Generate(ctx, pool, loadgen.Options{Schema: *schema, Scale: *scale, Seed: *seed, Reset: *reset, Log: log})
	if err != nil {
		log.Error("generate", "err", err)
		os.Exit(1)
	}
	for _, t := range loadgen.Tables {
		fmt.Printf("%-18s %12d\n", t, st[t])
	}
	fmt.Printf("done in %s\n", time.Since(start).Round(time.Second))
}

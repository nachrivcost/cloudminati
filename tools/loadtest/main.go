// Command loadtest runs the load test against a real
// instance with the synthetic provider in load mode. It is a test tool and is not shipped.
//
//	loadtest seed       clients, projects and synthetic accounts, plus deleted resources
//	loadtest inventory  host inventories on synced VMs (6.5 M items at the reference volume)
//	loadtest attributes custom attribute values on synced resources
//	loadtest certificates certificate locations on synced resources
//	loadtest agents     HTTPS agents on those hosts reporting to the ingest listener
//	loadtest run        concurrent searches during the sync, sync age and a report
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
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: loadtest seed|inventory|attributes|certificates|agents|run [flags]")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	dbURL := fs.String("database-url", os.Getenv("CLOUDMINATI_DATABASE_URL"), "PostgreSQL URL (env CLOUDMINATI_DATABASE_URL)")
	var run func(context.Context, *pgxpool.Pool) error
	switch os.Args[1] {
	case "seed":
		o := seedOptions{}
		fs.IntVar(&o.Clients, "clients", 500, "clients, one project each")
		fs.IntVar(&o.Accounts, "accounts", 5000, "synthetic accounts, spread over the projects")
		fs.IntVar(&o.Deleted, "deleted", 3000000, "deleted resources")
		run = func(ctx context.Context, pool *pgxpool.Pool) error { return seed(ctx, pool, o, log) }
	case "inventory":
		o := inventoryOptions{}
		fs.IntVar(&o.Hosts, "hosts", 50000, "VMs with a host inventory")
		fs.IntVar(&o.Items, "items", 130, "packages per host")
		run = func(ctx context.Context, pool *pgxpool.Pool) error { return inventory(ctx, pool, o, log) }
	case "attributes":
		run = func(ctx context.Context, pool *pgxpool.Pool) error { return attributes(ctx, pool, log) }
	case "certificates":
		n := fs.Int("n", 50000, "resources with a certificate")
		run = func(ctx context.Context, pool *pgxpool.Pool) error { return certificates(ctx, pool, *n, log) }
	case "agents":
		o := agentsOptions{}
		fs.StringVar(&o.URL, "url", "http://localhost:8081", "ingest listener URL")
		fs.IntVar(&o.Hosts, "hosts", 50000, "hosts with an agent")
		fs.DurationVar(&o.Interval, "interval", 6*time.Hour, "report interval of each agent (agent default)")
		fs.DurationVar(&o.Duration, "duration", 0, "how long to report; 0 = until interrupted")
		fs.IntVar(&o.Workers, "workers", 16, "concurrent reports")
		fs.Float64Var(&o.Change, "change", 0.1, "share of reports with 1 to 3 new versions")
		fs.StringVar(&o.Out, "out", "loadtest", "prefix of the report file")
		images := fs.String("images", "", "file with repository@sha256 images, one per line: each host runs one of them")
		run = func(ctx context.Context, pool *pgxpool.Pool) error {
			if *images != "" {
				refs, err := readList(*images)
				if err != nil {
					return err
				}
				o.Images = refs
			}
			return agentsLoad(ctx, pool, o, log)
		}
	case "run":
		o := runOptions{}
		fs.StringVar(&o.URL, "url", "http://localhost:8080", "Cloudminati URL")
		fs.StringVar(&o.Email, "email", os.Getenv("LOADTEST_EMAIL"), "admin email (env LOADTEST_EMAIL)")
		fs.StringVar(&o.Password, "password", os.Getenv("LOADTEST_PASSWORD"), "password (env LOADTEST_PASSWORD)")
		fs.IntVar(&o.Users, "users", 20, "concurrent users")
		fs.DurationVar(&o.Duration, "duration", 0, "how long to search; 0 = until interrupted")
		fs.StringVar(&o.Out, "out", "loadtest", "prefix of the CSV and report files")
		fs.StringVar(&o.Scan, "scan", "", "file with image references to scan in the background, one per line")
		fs.StringVar(&o.Binary, "cloudminati", "cloudminati", "binary used for background scans")
		run = func(ctx context.Context, pool *pgxpool.Pool) error { return runLoad(ctx, pool, o, log) }
	default:
		fmt.Fprintln(os.Stderr, "usage: loadtest seed|inventory|attributes|certificates|agents|run [flags]")
		os.Exit(2)
	}
	_ = fs.Parse(os.Args[2:])
	if *dbURL == "" {
		fmt.Fprintln(os.Stderr, "loadtest: -database-url or CLOUDMINATI_DATABASE_URL is required")
		os.Exit(2)
	}
	pool, err := pgxpool.New(ctx, *dbURL)
	if err != nil {
		log.Error("connect", "err", err)
		os.Exit(1)
	}
	defer pool.Close()
	if err := run(ctx, pool); err != nil {
		log.Error(os.Args[1], "err", err)
		os.Exit(1)
	}
}

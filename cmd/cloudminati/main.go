// Command cloudminati is the Cloudminati server.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"runtime/debug"
	"slices"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	awsonboarding "github.com/nachrivcost/cloudminati/deploy/onboarding/aws"
	"github.com/nachrivcost/cloudminati/internal/agents"
	"github.com/nachrivcost/cloudminati/internal/api"
	"github.com/nachrivcost/cloudminati/internal/audit"
	"github.com/nachrivcost/cloudminati/internal/auth"
	"github.com/nachrivcost/cloudminati/internal/catalog"
	"github.com/nachrivcost/cloudminati/internal/certificates"
	"github.com/nachrivcost/cloudminati/internal/clientip"
	"github.com/nachrivcost/cloudminati/internal/config"
	"github.com/nachrivcost/cloudminati/internal/connections"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/cryptography"
	"github.com/nachrivcost/cloudminati/internal/db"
	"github.com/nachrivcost/cloudminati/internal/discovery"
	"github.com/nachrivcost/cloudminati/internal/hierarchy"
	"github.com/nachrivcost/cloudminati/internal/imagescan"
	"github.com/nachrivcost/cloudminati/internal/logging"
	"github.com/nachrivcost/cloudminati/internal/metadata"
	"github.com/nachrivcost/cloudminati/internal/queue"
	"github.com/nachrivcost/cloudminati/internal/registries"
	"github.com/nachrivcost/cloudminati/internal/retention"
	"github.com/nachrivcost/cloudminati/internal/scanner"
	"github.com/nachrivcost/cloudminati/internal/search"
	"github.com/nachrivcost/cloudminati/internal/secrets"
	"github.com/nachrivcost/cloudminati/internal/server"
	"github.com/nachrivcost/cloudminati/internal/serverless"
	"github.com/nachrivcost/cloudminati/internal/store"
	"github.com/nachrivcost/cloudminati/internal/syftproc"
	"github.com/nachrivcost/cloudminati/internal/syncer"
	"github.com/nachrivcost/cloudminati/internal/webui"
	"github.com/nachrivcost/cloudminati/internal/worker"
	"github.com/nachrivcost/cloudminati/providers/all"
	"github.com/nachrivcost/cloudminati/providers/synthetic"
)

const usage = `Usage: cloudminati <command> [flags]

Commands:
  server    run the server with the roles given by --roles (web, ingest, worker)
  migrate   apply pending database migrations and exit
  keys generate   print a new random key-encryption key
  keys rotate     rewrap every stored secret with the active key (CLOUDMINATI_KEK)
  scan <image@digest>   scan one image now, with the registry access of the instance, and print the result
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	time.Local = time.UTC // a certificate valid until the end of 9999 has no RFC 3339 form east of UTC
	os.Exit(run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "server":
		return withSetup(ctx, args[1:], getenv, stderr, runServer)
	case "migrate":
		return withSetup(ctx, args[1:], getenv, stderr, runMigrate)
	case "keys":
		switch {
		case len(args) > 1 && args[1] == "generate":
			_, _ = fmt.Fprintln(stdout, secrets.GenerateKey())
			return 0
		case len(args) > 1 && args[1] == "rotate":
			return withSetup(ctx, args[2:], getenv, stderr, runRotate)
		}
		_, _ = fmt.Fprint(stderr, usage)
		return 2
	case "scan":
		if len(args) != 2 {
			_, _ = fmt.Fprint(stderr, usage)
			return 2
		}
		return withSetup(ctx, nil, getenv, stderr, func(ctx context.Context, cfg config.Config, log *slog.Logger) error {
			return runScan(ctx, cfg, log, args[1], stdout)
		})
	case "help", "-h", "--help":
		_, _ = fmt.Fprint(stderr, usage)
		return 0
	default:
		_, _ = fmt.Fprintf(stderr, "unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}

// withSetup loads the configuration and the logger, then runs cmd.
func withSetup(ctx context.Context, args []string, getenv func(string) string, stderr io.Writer,
	cmd func(context.Context, config.Config, *slog.Logger) error,
) int {
	cfg, err := config.Load(args, getenv)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "config: %v\n", err)
		return 2
	}
	log, err := logging.New(stderr, cfg.Log.Level, cfg.Log.Format, cfg.Secrets())
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "logger: %v\n", err)
		return 2
	}
	if cfg.Database.URL == "" {
		log.Error(config.EnvPrefix + "DATABASE_URL or " + config.EnvPrefix + "DATABASE_URL_FILE is required")
		return 2
	}
	if err := cmd(ctx, cfg, log); err != nil {
		log.Error("failed", "err", err)
		return 1
	}
	return 0
}

func runMigrate(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	conn, err := db.Open(ctx, cfg.Database.URL)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	return db.Migrate(ctx, conn, log)
}

func openVault(ctx context.Context, cfg config.Config, pool *pgxpool.Pool) (*secrets.Vault, error) {
	keys, err := secrets.ParseKeys(cfg.Keys.KEK, cfg.Keys.Retired)
	if err != nil {
		return nil, err
	}
	return secrets.Open(ctx, pool, keys)
}

func runRotate(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	pool, err := pgxpool.New(ctx, cfg.Database.URL)
	if err != nil {
		return err
	}
	defer pool.Close()
	vault, err := openVault(ctx, cfg, pool)
	if err != nil {
		return err
	}
	n, err := vault.Rotate(ctx)
	if err != nil {
		return err
	}
	log.Info("rotated secrets to the active key", "rewrapped", n, "key", vault.KeyIDs()[0])
	return nil
}

func runServer(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	conn, err := db.Open(ctx, cfg.Database.URL)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if err := db.CheckSchema(ctx, conn); err != nil {
		return fmt.Errorf("refusing to start: %w", err)
	}
	pool, err := pgxpool.New(ctx, cfg.Database.URL)
	if err != nil {
		return fmt.Errorf("open database pool: %w", err)
	}
	defer pool.Close()
	var vault *secrets.Vault
	if slices.Equal(cfg.Roles, []string{config.RoleIngest}) {
		// The ingest role faces the agents and never decrypts credentials.
		vault = secrets.Locked(pool)
	} else if vault, err = openVault(ctx, cfg, pool); err != nil {
		return fmt.Errorf("refusing to start: %w", err)
	} else if !vault.Enabled() {
		log.Warn("no key-encryption key configured: cloud credentials cannot be stored until CLOUDMINATI_KEK_FILE is set")
	}
	// Collect garbage before the container's limit, not after it.
	if limit := syftproc.ContainerMemory(); limit > 0 && os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(limit / 10 * 8)
	}
	providers := all.Providers()
	if cfg.SyntheticProvider {
		scfg := synthetic.DemoConfig()
		if cfg.SyntheticLoad {
			scfg = synthetic.LoadTestConfig()
		}
		providers = append(providers, synthetic.New(scfg))
		log.Warn("the synthetic provider is enabled: it serves fake accounts syn-000001 and up, for demos and load tests")
	}
	registry, err := provider.NewRegistry(providers...)
	if err != nil {
		return err
	}
	if err := catalog.Sync(ctx, pool, registry); err != nil {
		return fmt.Errorf("sync type catalog: %w", err)
	}
	authSvc, err := auth.New(pool)
	if err != nil {
		return err
	}
	conns := connections.New(pool, vault)
	if cfg.SyntheticProvider {
		if err := conns.EnsureAmbient(ctx, synthetic.ID); err != nil {
			return err
		}
	}

	disc := discovery.New(pool, registry, conns)
	auditSvc := audit.New(pool, registry, conns, log)
	retentionSvc := retention.New(pool, log)
	scanNets, _ := cfg.Scanner.Networks() // validated by config.Load
	scanCfg := scanner.Config{
		Concurrency: cfg.Scanner.Concurrency, MaxImageSize: cfg.Scanner.MaxImageSize, TmpDirLimit: cfg.Scanner.TmpDirLimit,
		Memory: cfg.Scanner.MemoryLimit, Timeout: cfg.Scanner.Timeout, Platform: cfg.Scanner.Platform, AllowedNetworks: scanNets, AllowHTTP: cfg.Scanner.AllowHTTP,
	}
	scanSvc := scanner.New(pool, nil, scanCfg, log)
	regSvc := registries.New(pool, registry, conns, vault)
	scanSvc.SetResolver(regSvc.Resolve)

	agentSvc := agents.New(pool, scanSvc)
	// The worker role runs jobs; the other roles only insert them (manual sync).
	var workers *river.Workers
	if cfg.Has(config.RoleWorker) {
		imagescan.CleanTemp()
		workers = river.NewWorkers()
		river.AddWorker(workers, &worker.SyncWorker{Pool: pool, Syncer: syncer.New(pool, registry, conns, log)})
		river.AddWorker(workers, &worker.DiscoveryWorker{Discovery: disc})
		river.AddWorker(workers, &worker.AuditWorker{Audit: auditSvc})
		river.AddWorker(workers, &worker.RetentionWorker{Retention: retentionSvc})
		if cfg.Scanner.Dir != "" {
			// Syft's image layers go to TMPDIR (an ephemeral volume).
			if err := os.Setenv("TMPDIR", cfg.Scanner.Dir); err != nil {
				return err
			}
		}
		river.AddWorker(workers, &worker.ScanWorker{Scanner: scanSvc, Limit: cfg.Scanner.Timeout})
		river.AddWorker(workers, &worker.ServerlessWorker{Serverless: serverless.New(pool, registry, scanSvc)})
		river.AddWorker(workers, &worker.MailboxWorker{Agents: agentSvc, Source: agents.AccountMailboxes{Pool: pool, Registry: registry, Connections: conns}})
	}
	qcfg := queue.DefaultConfig()
	qcfg.MaxWorkers = cfg.Worker.Concurrency
	qcfg.Queues = map[string]int{scanner.QueueScan: cfg.Scanner.Concurrency}
	jobs, err := queue.NewClient(pool, workers, qcfg, log)
	if err != nil {
		return fmt.Errorf("job queue: %w", err)
	}
	scanSvc.SetJobs(jobs)

	proxies, err := clientip.Parse(cfg.TrustedProxies)
	if err != nil {
		return err
	}
	searcher := search.New(pool)
	searcher.GapsTTL = time.Minute
	apiHandler, mcpHandler := api.NewWithMCP(api.Deps{
		Pool:         pool,
		Queue:        jobs,
		Auth:         authSvc,
		OIDC:         auth.NewOIDC(authSvc, vault),
		Hierarchy:    hierarchy.New(pool, registry.IDs()),
		Registry:     registry,
		Search:       searcher,
		Store:        store.New(pool),
		Connections:  conns,
		Discovery:    disc,
		Retention:    retentionSvc,
		Certificates: certificates.New(pool),
		Crypto:       cryptography.New(pool),
		Metadata:     metadata.New(pool),
		Registries:   regSvc,
		Agents:       agentSvc,
		HubIdentity: func(ctx context.Context, c store.CloudConnection) (string, error) {
			p, _ := registry.Provider(c.Provider)
			hub, ok := p.(interface {
				HubIdentity(context.Context, provider.Account) (string, error)
			})
			if !ok {
				return "", errors.New("not available for this provider")
			}
			acc, err := conns.HubAccount(ctx, c)
			if err != nil {
				return "", err
			}
			return hub.HubIdentity(ctx, acc)
		},
		AWSRoleTemplate:     awsonboarding.RoleTemplate,
		AWSStackSetTemplate: awsonboarding.StackSetTemplate,
		AWSRoleTemplateURL:  cfg.AWS.RoleTemplateURL,
		Log:                 log,
		CookieSecure:        cfg.Auth.CookieSecure,
		ClientIP:            proxies,
		OverviewCacheTTL:    time.Minute,
	})
	handlers := server.Handlers{UI: webui.Handler(), Agent: agents.Handler(agentSvc, log), API: apiHandler, MCP: mcpHandler}
	srv, err := server.New(cfg, log, handlers)
	if err != nil {
		return err
	}
	if cfg.Has(config.RoleWeb) {
		if err := authSvc.Bootstrap(ctx, cfg.Auth.BootstrapAdminEmail, cfg.Auth.BootstrapAdminPassword, log); err != nil {
			return err
		}
		srv.Go("session-cleanup", every(time.Hour, func(ctx context.Context) {
			if _, err := authSvc.CleanSessions(ctx); err != nil && ctx.Err() == nil {
				log.Error("clean sessions", "err", err)
			}
			if _, err := authSvc.CleanAPITokens(ctx); err != nil && ctx.Err() == nil {
				log.Error("clean api tokens", "err", err)
			}
		}))
	}
	srv.Metrics().MustRegister(worker.Metrics{Pool: pool, Log: log})
	if cfg.Has(config.RoleWorker) {
		connConfig, err := pgx.ParseConfig(cfg.Database.URL)
		if err != nil {
			return fmt.Errorf("parse database url: %w", err)
		}
		ensurePartitions := func(ctx context.Context) {
			if err := db.EnsureChangeEventPartitions(ctx, pool, time.Now(), 2); err != nil && ctx.Err() == nil {
				log.Error("change_events partitions", "err", err)
			}
		}
		ensurePartitions(ctx)
		srv.Go("partitions", every(24*time.Hour, ensurePartitions))
		srv.Go("audit-purge", every(24*time.Hour, func(ctx context.Context) {
			if _, err := auditSvc.Purge(ctx); err != nil && ctx.Err() == nil {
				log.Error("purge audit events", "err", err)
			}
		}))
		queueRetention := func(ctx context.Context) {
			if _, err := queue.Insert(ctx, jobs, worker.RetentionArgs{}, nil); err != nil && ctx.Err() == nil {
				log.Error("queue retention", "err", err)
			}
		}
		queueRetention(ctx)
		srv.Go("retention", every(24*time.Hour, queueRetention))
		srv.Go("scan-queue", every(5*time.Minute, func(ctx context.Context) {
			if _, err := scanSvc.QueueWaiting(ctx); err != nil && ctx.Err() == nil {
				log.Error("queue image scans", "err", err)
			}
		}))
		srv.Go("agents-stale", every(15*time.Minute, func(ctx context.Context) {
			if _, err := agentSvc.MarkStale(ctx); err != nil && ctx.Err() == nil {
				log.Error("mark stale agents", "err", err)
			}
		}))
		srv.Go("jobs", func(ctx context.Context) error {
			if err := jobs.Start(ctx); err != nil {
				return err
			}
			<-ctx.Done()
			return jobs.Stop(context.WithoutCancel(ctx))
		})
		planner := &worker.Planner{Pool: pool, Client: jobs, Interval: cfg.Worker.SyncInterval, Log: log}
		srv.Go("scheduler", worker.Scheduler(connConfig, log, planner.Run))
	}
	return srv.Run(ctx)
}

// every runs fn at each interval until ctx ends.
func every(d time.Duration, fn func(context.Context)) func(context.Context) error {
	return func(ctx context.Context) error {
		t := time.NewTicker(d)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return nil
			case <-t.C:
				fn(ctx)
			}
		}
	}
}

// runScan scans one image synchronously, for operators and live checks.
func runScan(ctx context.Context, cfg config.Config, log *slog.Logger, image string, stdout io.Writer) error {
	ref, err := scanner.ParseRef(image)
	if err != nil {
		return err
	}
	pool, err := pgxpool.New(ctx, cfg.Database.URL)
	if err != nil {
		return err
	}
	defer pool.Close()
	vault, err := openVault(ctx, cfg, pool)
	if err != nil {
		return err
	}
	registry, err := provider.NewRegistry(all.Providers()...)
	if err != nil {
		return err
	}
	if cfg.Scanner.Dir != "" {
		if err := os.Setenv("TMPDIR", cfg.Scanner.Dir); err != nil {
			return err
		}
	}
	scanNets, _ := cfg.Scanner.Networks() // validated by config.Load
	svc := scanner.New(pool, nil, scanner.Config{
		Concurrency: 1, MaxImageSize: cfg.Scanner.MaxImageSize, TmpDirLimit: cfg.Scanner.TmpDirLimit,
		Memory: cfg.Scanner.MemoryLimit, Timeout: cfg.Scanner.Timeout, Platform: cfg.Scanner.Platform, AllowedNetworks: scanNets, AllowHTTP: cfg.Scanner.AllowHTTP,
	}, log)
	svc.SetResolver(registries.New(pool, registry, connections.New(pool, vault), vault).Resolve)
	id, err := svc.Request(ctx, ref, "")
	if err != nil {
		return err
	}
	if err := svc.Scan(ctx, id, true); err != nil {
		return err
	}
	var status, reason, osName string
	if err := pool.QueryRow(ctx, `SELECT scan_status, coalesce(scan_reason, ''), coalesce(os_name || ' ' || os_version, '') FROM images WHERE id = $1`, id).
		Scan(&status, &reason, &osName); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "%s\nstatus: %s %s\nos: %s\n", ref, status, reason, osName)
	rows, err := pool.Query(ctx, `SELECT i.kind, count(*) FROM inventory_items i JOIN inventories v ON v.id = i.inventory_id
		WHERE v.image_id = $1 GROUP BY 1 ORDER BY 1`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var n int
		if err := rows.Scan(&kind, &n); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(stdout, "%s: %d\n", kind, n)
	}
	return rows.Err()
}

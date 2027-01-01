// Package db opens the PostgreSQL database, applies migrations and checks the schema at startup.
package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"github.com/nachrivcost/cloudminati/internal/db/migrations"
)

// RequiredExtensions must exist in the database.
var RequiredExtensions = []string{"pg_trgm"}

// Lock retries every 2 s for up to 15 min, enough for long data migrations in another process.
const (
	lockPeriod    = 2
	lockAttempts  = 450
	versionsTable = "goose_db_version"
)

var (
	// ErrSchemaNewer means the database was migrated by a newer binary (downgrade).
	ErrSchemaNewer = errors.New("database schema is newer than this binary")
	// ErrSchemaPending means migrations have not been applied yet.
	ErrSchemaPending = errors.New("database schema has pending migrations")
)

// connectTimeout applies when the URL has no connect_timeout: a filtered port would hang for minutes.
const connectTimeout = 15 * time.Second

// Open connects to PostgreSQL and checks the connection.
func Open(ctx context.Context, url string) (*sql.DB, error) {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if cfg.ConnectTimeout == 0 {
		cfg.ConnectTimeout = connectTimeout
	}
	db := stdlib.OpenDB(*cfg)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("connect to database: %w", err)
	}
	return db, nil
}

// Migrate applies pending migrations. Concurrent runs are serialised with an advisory lock.
func Migrate(ctx context.Context, db *sql.DB, log *slog.Logger) error {
	return migrate(ctx, db, log, migrations.SQL, migrations.Go)
}

// CheckSchema fails unless the schema matches this binary exactly and the extensions exist.
func CheckSchema(ctx context.Context, db *sql.DB) error {
	return checkSchema(ctx, db, migrations.SQL, migrations.Go)
}

func migrate(ctx context.Context, db *sql.DB, log *slog.Logger, fsys fs.FS, goMigrations []*goose.Migration) error {
	p, err := newProvider(db, fsys, goMigrations, log)
	if err != nil {
		return err
	}
	if err := checkNotNewer(ctx, p); err != nil {
		return err
	}
	results, err := p.Up(ctx)
	if err != nil {
		if extErr := asExtensionError(ctx, db, err); extErr != nil {
			return extErr
		}
		return fmt.Errorf("apply migrations: %w", err)
	}
	for _, r := range results {
		log.Info("migration applied", "version", r.Source.Version, "path", r.Source.Path, "duration", r.Duration)
	}
	v, err := p.GetDBVersion(ctx)
	if err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	log.Info("schema up to date", "version", v, "applied", len(results))
	return nil
}

func checkSchema(ctx context.Context, db *sql.DB, fsys fs.FS, goMigrations []*goose.Migration) error {
	p, err := newProvider(db, fsys, goMigrations, slog.New(slog.DiscardHandler))
	if err != nil {
		return err
	}
	if err := checkNotNewer(ctx, p); err != nil {
		return err
	}
	pending, err := p.HasPending(ctx)
	if err != nil {
		return fmt.Errorf("check pending migrations: %w", err)
	}
	if pending {
		return fmt.Errorf("%w: run `cloudminati migrate` before starting the server", ErrSchemaPending)
	}
	missing, err := missingExtensions(ctx, db)
	if err != nil {
		return err
	}
	if len(missing) > 0 {
		return extensionError(ctx, db, missing[0], "is not installed")
	}
	return nil
}

func newProvider(db *sql.DB, fsys fs.FS, goMigrations []*goose.Migration, log *slog.Logger) (*goose.Provider, error) {
	locker, err := lock.NewPostgresSessionLocker(lock.WithLockTimeout(lockPeriod, lockAttempts))
	if err != nil {
		return nil, err
	}
	p, err := goose.NewProvider(goose.DialectPostgres, db, fsys,
		goose.WithSessionLocker(locker),
		goose.WithDisableGlobalRegistry(true),
		goose.WithGoMigrations(goMigrations...),
		goose.WithTableName(versionsTable),
		goose.WithSlog(log),
	)
	if err != nil {
		return nil, fmt.Errorf("load migrations: %w", err)
	}
	return p, nil
}

// checkNotNewer rejects a database migrated by a newer binary, so a downgrade cannot corrupt data.
func checkNotNewer(ctx context.Context, p *goose.Provider) error {
	dbVersion, err := p.GetDBVersion(ctx)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "42P01" { // undefined_table: never migrated
			return nil
		}
		return fmt.Errorf("read schema version: %w", err)
	}
	var latest int64
	if src := p.ListSources(); len(src) > 0 {
		latest = src[len(src)-1].Version
	}
	if dbVersion > latest {
		return fmt.Errorf("%w: database is at version %d, this binary knows up to %d; run the newer version or restore a backup taken before the upgrade",
			ErrSchemaNewer, dbVersion, latest)
	}
	return nil
}

// asExtensionError turns a failed CREATE EXTENSION of a required extension into instructions.
// Extensions are created by migrations, inside the advisory lock, so concurrent runs do not race.
func asExtensionError(ctx context.Context, db *sql.DB, err error) error {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || !strings.Contains(pgErr.Message, "extension") {
		return nil
	}
	for _, ext := range RequiredExtensions {
		if !strings.Contains(pgErr.Message, `"`+ext+`"`) {
			continue
		}
		if pgErr.Code == "42501" { // insufficient_privilege
			return extensionError(ctx, db, ext, "cannot be created by this user")
		}
		return extensionError(ctx, db, ext, "could not be created ("+pgErr.Message+")")
	}
	return nil
}

func missingExtensions(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, "SELECT extname FROM pg_extension")
	if err != nil {
		return nil, fmt.Errorf("list extensions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var installed []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		installed = append(installed, name)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var missing []string
	for _, ext := range RequiredExtensions {
		if !slices.Contains(installed, ext) {
			missing = append(missing, ext)
		}
	}
	return missing, nil
}

// extensionError explains how to fix a missing extension on self-managed PostgreSQL, RDS and Cloud SQL.
func extensionError(ctx context.Context, db *sql.DB, ext, problem string) error {
	var user, dbname string
	var available bool
	_ = db.QueryRowContext(ctx,
		"SELECT current_user, current_database(), EXISTS (SELECT 1 FROM pg_available_extensions WHERE name = $1)", ext,
	).Scan(&user, &dbname, &available)

	if !available {
		return fmt.Errorf("required PostgreSQL extension %s %s and is not available on this server: "+
			"install the PostgreSQL contrib package (e.g. postgresql-contrib) on the database host, then run `cloudminati migrate` again", ext, problem)
	}
	return fmt.Errorf("required PostgreSQL extension %s %s. Either grant the user CREATE on the database "+
		"(GRANT CREATE ON DATABASE %q TO %q; enough on PostgreSQL 13+ and RDS, where %s is a trusted extension), "+
		"or have an administrator run `CREATE EXTENSION %s;` in database %q (on Cloud SQL, a member of cloudsqlsuperuser). "+
		"Then run `cloudminati migrate` again", ext, problem, dbname, user, ext, ext, dbname)
}

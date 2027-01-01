package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"net/url"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/pressly/goose/v3"

	"github.com/nachrivcost/cloudminati/internal/db/migrations"
	"github.com/nachrivcost/cloudminati/internal/pgtest"
)

var discard = slog.New(slog.DiscardHandler)

func open(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	db, err := Open(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func exec(t *testing.T, db *sql.DB, query string) {
	t.Helper()
	if _, err := db.ExecContext(t.Context(), query); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// withExtra returns the real SQL migrations plus extra files.
func withExtra(t *testing.T, extra fstest.MapFS) fs.FS {
	t.Helper()
	out := fstest.MapFS{}
	entries, err := fs.ReadDir(migrations.SQL, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		b, err := fs.ReadFile(migrations.SQL, e.Name())
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = &fstest.MapFile{Data: b}
	}
	maps.Copy(out, extra)
	return out
}

func TestMigrateAndCheck(t *testing.T) {
	t.Parallel()
	db := open(t, pgtest.URL(t))

	if err := CheckSchema(t.Context(), db); !errors.Is(err, ErrSchemaPending) {
		t.Fatalf("fresh database: err = %v, want ErrSchemaPending", err)
	}
	for range 2 {
		if err := Migrate(t.Context(), db, discard); err != nil {
			t.Fatal(err)
		}
	}
	if err := CheckSchema(t.Context(), db); err != nil {
		t.Fatalf("after migrate: %v", err)
	}
}

func TestConcurrentMigrations(t *testing.T) {
	t.Parallel()
	dsn := pgtest.URL(t)

	// A slow SQL migration followed by a Go one: without the lock, a second runner would fail
	// creating the table or apply the Go migration twice.
	fsys := withExtra(t, fstest.MapFS{
		"00100_slow.sql": {Data: []byte("-- +goose Up\nCREATE TABLE runs (n int NOT NULL);\nSELECT pg_sleep(2);\n")},
	})
	goMigrations := []*goose.Migration{
		goose.NewGoMigration(101, &goose.GoFunc{RunTx: func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, "INSERT INTO runs VALUES (1)")
			return err
		}}, nil),
	}

	const runners = 3
	errs := make([]error, runners)
	var wg sync.WaitGroup
	for i := range runners {
		db := open(t, dsn)
		wg.Go(func() { errs[i] = migrate(t.Context(), db, discard, fsys, goMigrations) })
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("runner %d: %v", i, err)
		}
	}

	db := open(t, dsn)
	var runs, applied, distinct int
	if err := db.QueryRowContext(t.Context(), "SELECT count(*) FROM runs").Scan(&runs); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(t.Context(),
		"SELECT count(*), count(DISTINCT version_id) FROM goose_db_version WHERE version_id > 0").Scan(&applied, &distinct); err != nil {
		t.Fatal(err)
	}
	if runs != 1 {
		t.Errorf("Go migration ran %d times, want 1", runs)
	}
	sqlFiles, err := fs.Glob(migrations.SQL, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	if want := len(sqlFiles) + 2; applied != distinct || applied != want {
		t.Errorf("versions recorded = %d (distinct %d), want %d once each", applied, distinct, want)
	}
}

func TestDowngradeRejected(t *testing.T) {
	t.Parallel()
	db := open(t, pgtest.URL(t))

	newer := withExtra(t, fstest.MapFS{"09999_future.sql": {Data: []byte("-- +goose Up\nCREATE TABLE future (id int);\n")}})
	if err := migrate(t.Context(), db, discard, newer, nil); err != nil {
		t.Fatal(err)
	}

	err := CheckSchema(t.Context(), db)
	if !errors.Is(err, ErrSchemaNewer) {
		t.Fatalf("CheckSchema: err = %v, want ErrSchemaNewer", err)
	}
	if !strings.Contains(err.Error(), "version 9999") {
		t.Errorf("error should name the database version: %v", err)
	}
	if err := Migrate(t.Context(), db, discard); !errors.Is(err, ErrSchemaNewer) {
		t.Fatalf("Migrate: err = %v, want ErrSchemaNewer", err)
	}
}

func TestExtensionWithoutPrivilege(t *testing.T) {
	t.Parallel()
	dsn := pgtest.URL(t)
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	dbName := strings.TrimPrefix(u.Path, "/")
	role := "limited_" + strings.ToLower(rand.Text()[:8])
	admin := open(t, dsn)
	exec(t, admin, "CREATE ROLE "+role+" LOGIN PASSWORD 'limited'")
	t.Cleanup(func() {
		// Without superuser (RDS, Cloud SQL) DROP OWNED needs the privileges of the role.
		for _, q := range []string{"GRANT " + role + " TO CURRENT_USER", "DROP OWNED BY " + role, "DROP ROLE " + role} {
			if _, err := admin.ExecContext(context.Background(), q); err != nil {
				t.Errorf("%s: %v", q, err)
			}
		}
	})
	exec(t, admin, "GRANT CREATE ON SCHEMA public TO "+role)
	u.User = url.UserPassword(role, "limited")

	err = Migrate(t.Context(), open(t, u.String()), discard)
	if err == nil {
		t.Fatal("expected an error: the user cannot create pg_trgm")
	}
	for _, want := range []string{"pg_trgm cannot be created by this user", fmt.Sprintf(`GRANT CREATE ON DATABASE %q TO %q`, dbName, role), "CREATE EXTENSION pg_trgm;", "cloudsqlsuperuser"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q:\n%v", want, err)
		}
	}

	exec(t, admin, "GRANT CREATE ON DATABASE "+dbName+" TO "+role)
	if err := Migrate(t.Context(), open(t, u.String()), discard); err != nil {
		t.Fatalf("with CREATE on the database (trusted extension): %v", err)
	}
}

func TestExtensionDropped(t *testing.T) {
	t.Parallel()
	db := open(t, pgtest.URL(t))
	if err := Migrate(t.Context(), db, discard); err != nil {
		t.Fatal(err)
	}
	exec(t, db, "DROP EXTENSION pg_trgm CASCADE")

	err := CheckSchema(t.Context(), db)
	if err == nil || !strings.Contains(err.Error(), "pg_trgm is not installed") || !strings.Contains(err.Error(), "CREATE EXTENSION pg_trgm;") {
		t.Fatalf("err = %v", err)
	}
}

// TestCertificateOwnerRepairs: rows an agent wrote before the provider's are repaired from what
// the instance had parsed itself.
func TestCertificateOwnerRepairs(t *testing.T) {
	t.Parallel()
	db := open(t, pgtest.URL(t))
	p, err := newProvider(db, migrations.SQL, migrations.Go, discard)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(t.Context(), 37); err != nil {
		t.Fatal(err)
	}
	exec(t, db, `INSERT INTO normalized_types (id, label_es) VALUES ('certificate', 'Certificado') ON CONFLICT DO NOTHING;
		INSERT INTO cloud_accounts (provider, external_id, name, status) VALUES ('aws', '111111111111', 'a', 'pending');
		INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, name, region, scope_region, collector, content_hash, attributes)
			SELECT id, 'aws', 'aws.acm.certificate', 'certificate', 'arn:1', 'shop', 'r', 'r', 'c', '\x00', jsonb_build_object('fingerprint', repeat('a', 64),
				'subject', 'CN=real', 'issuer', 'CN=CA', 'serial', '01', 'sans', jsonb_build_array('real.example.com'), 'not_before', '2026-01-01T00:00:00Z',
				'not_after', '2027-01-01T00:00:00Z', 'key_algorithm', 'rsa', 'key_bits', 2048, 'signature_algorithm', 'SHA256-RSA') FROM cloud_accounts;
		INSERT INTO certificates (sha256, subject, issuer, serial, sans, not_before, not_after, key_algorithm, signature_algorithm, self_signed)
			SELECT repeat(f, 64), 'CN=declared', 'CN=CA', '01', '{}', now(), now(), 'rsa', 'SHA256-RSA', false FROM unnest(ARRAY['a', 'b']) f;
		INSERT INTO certificate_locations (certificate_id, resource_id, source)
			SELECT c.id, r.id, 'provider' FROM certificates c, resources r WHERE c.sha256 = repeat('a', 64)`)
	if _, err := p.Up(t.Context()); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.QueryRowContext(t.Context(), `SELECT string_agg(left(key, 1) || ' ' || subject || ' ' || verified || ' ' || extract(year FROM not_after), ',' ORDER BY key)
		FROM certificates WHERE key = sha256`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, "a CN=real true 2027,b CN=declared false") {
		t.Errorf("certificates = %s", got)
	}
	if _, err := p.DownTo(t.Context(), 37); err != nil {
		t.Errorf("down: %v", err)
	}
}

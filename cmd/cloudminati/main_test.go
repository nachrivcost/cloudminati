package main

import (
	"bytes"
	"context"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/pgtest"
	"github.com/nachrivcost/cloudminati/internal/secrets"
)

// syncBuffer lets the test read the log while the server writes to it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestSecretNotLogged(t *testing.T) {
	dbURL := pgtest.URL(t)
	u, err := url.Parse(dbURL)
	if err != nil {
		t.Fatal(err)
	}
	password, _ := u.User.Password()
	kek := secrets.GenerateKey()
	const adminPassword = "bootstrap admin password"

	file := filepath.Join(t.TempDir(), "db-url")
	if err := os.WriteFile(file, []byte(dbURL+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if code := run(t.Context(), []string{"migrate"}, func(k string) string {
		return map[string]string{"CLOUDMINATI_DATABASE_URL": dbURL}[k]
	}, io.Discard, &bytes.Buffer{}); code != 0 {
		t.Fatalf("migrate exit code %d", code)
	}

	for name, env := range map[string]map[string]string{
		"env":  {"CLOUDMINATI_DATABASE_URL": dbURL},
		"file": {"CLOUDMINATI_DATABASE_URL_FILE": file},
	} {
		t.Run(name, func(t *testing.T) {
			env["CLOUDMINATI_LOG_LEVEL"] = "debug"
			env["CLOUDMINATI_KEK"] = kek
			env["CLOUDMINATI_BOOTSTRAP_ADMIN_EMAIL"] = "admin@example.com"
			env["CLOUDMINATI_BOOTSTRAP_ADMIN_PASSWORD"] = adminPassword
			env["CLOUDMINATI_WEB_ADDR"] = "127.0.0.1:0"
			env["CLOUDMINATI_INGEST_ADDR"] = "127.0.0.1:0"
			env["CLOUDMINATI_METRICS_ADDR"] = "127.0.0.1:0"

			out := &syncBuffer{}
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan int, 1)
			go func() { done <- run(ctx, []string{"server"}, func(k string) string { return env[k] }, io.Discard, out) }()

			deadline := time.Now().Add(10 * time.Second)
			for !strings.Contains(out.String(), `"msg":"listening"`) && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			cancel()
			if code := <-done; code != 0 {
				t.Fatalf("exit code %d:\n%s", code, out)
			}

			log := out.String()
			if !strings.Contains(log, `"msg":"starting"`) {
				t.Fatalf("server did not start:\n%s", log)
			}
			for _, secret := range []string{password, kek, adminPassword} {
				if strings.Contains(log, secret) {
					t.Fatalf("secret %q found in logs:\n%s", secret, log)
				}
			}
			if !strings.Contains(log, `"database_url":"[REDACTED]"`) {
				t.Errorf("database_url should be logged redacted:\n%s", log)
			}
		})
	}
}

func TestServerRefusesUnmigratedDatabase(t *testing.T) {
	dbURL := pgtest.URL(t)
	u, _ := url.Parse(dbURL)
	password, _ := u.User.Password()

	var out bytes.Buffer
	code := run(t.Context(), []string{"server"}, func(k string) string {
		return map[string]string{"CLOUDMINATI_DATABASE_URL": dbURL}[k]
	}, io.Discard, &out)
	if code != 1 || !strings.Contains(out.String(), "cloudminati migrate") {
		t.Fatalf("exit %d, output:\n%s", code, out.String())
	}
	if strings.Contains(out.String(), password) {
		t.Fatalf("password found in logs:\n%s", out.String())
	}
}

func TestServerRefusesWithoutKEK(t *testing.T) {
	dbURL := pgtest.URL(t)
	env := map[string]string{"CLOUDMINATI_DATABASE_URL": dbURL, "CLOUDMINATI_KEK": secrets.GenerateKey()}
	getenv := func(k string) string { return env[k] }
	if code := run(t.Context(), []string{"migrate"}, getenv, io.Discard, &bytes.Buffer{}); code != 0 {
		t.Fatalf("migrate exit code %d", code)
	}
	if code := run(t.Context(), []string{"keys", "rotate"}, getenv, io.Discard, &bytes.Buffer{}); code != 0 {
		t.Fatalf("rotate exit code %d", code)
	}
	pool, err := pgxpool.New(t.Context(), dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	keys, _ := secrets.ParseKeys(env["CLOUDMINATI_KEK"], "")
	vault, err := secrets.Open(t.Context(), pool, keys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vault.Create(t.Context(), pool, "test", []byte("secret"), nil); err != nil {
		t.Fatal(err)
	}

	delete(env, "CLOUDMINATI_KEK")
	var out bytes.Buffer
	if code := run(t.Context(), []string{"server"}, getenv, io.Discard, &out); code != 1 || !strings.Contains(out.String(), "CLOUDMINATI_KEK") {
		t.Fatalf("exit %d, output:\n%s", code, out.String())
	}
}

func TestKeysGenerate(t *testing.T) {
	var out bytes.Buffer
	if code := run(t.Context(), []string{"keys", "generate"}, func(string) string { return "" }, &out, io.Discard); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if _, err := secrets.ParseKey(out.String()); err != nil {
		t.Errorf("generated key %q: %v", out.String(), err)
	}
}

func TestUsage(t *testing.T) {
	var out bytes.Buffer
	if code := run(t.Context(), nil, func(string) string { return "" }, io.Discard, &out); code != 2 {
		t.Errorf("no args: exit %d", code)
	}
	if code := run(t.Context(), []string{"server"}, func(string) string { return "" }, io.Discard, &out); code != 2 {
		t.Errorf("no database url: exit %d", code)
	}
	if code := run(t.Context(), []string{"server", "--roles", "nope"}, func(string) string { return "" }, io.Discard, &out); code != 2 {
		t.Errorf("bad roles: exit %d", code)
	}
	if !strings.Contains(out.String(), "unknown role") {
		t.Errorf("output = %s", out.String())
	}
}

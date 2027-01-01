package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"os/exec"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	adminEmail    = "admin@example.com"
	adminPassword = "upgrade test password"
	dbPassword    = "upgrade"
)

// lab is one PostgreSQL container on its own network, shared by the old and new images.
type lab struct {
	name       string
	kek        string
	containers []string
	dbURL      string
}

func docker(ctx context.Context, args ...string) (string, error) {
	var out, errb bytes.Buffer
	cmd := exec.CommandContext(ctx, "docker", args...) //nolint:gosec // test tool, arguments built here
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("docker %s: %w: %s%s", args[0], err, errb.String(), out.String())
	}
	return strings.TrimSpace(out.String()), nil
}

func newLab(ctx context.Context) (*lab, error) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	l := &lab{name: "cm-upgrade-" + hex.EncodeToString(b[:4]), kek: base64.StdEncoding.EncodeToString(b)}
	if _, err := docker(ctx, "network", "create", l.name); err != nil {
		return nil, err
	}
	pg := l.name + "-pg"
	if _, err := docker(ctx, "run", "-d", "--name", pg, "--network", l.name, "-p", "127.0.0.1::5432",
		"-e", "POSTGRES_PASSWORD="+dbPassword, "-e", "POSTGRES_DB=cloudminati", "postgres:17"); err != nil {
		return l, err
	}
	l.containers = append(l.containers, pg)
	port, err := docker(ctx, "port", pg, "5432/tcp")
	if err != nil {
		return l, err
	}
	l.dbURL = fmt.Sprintf("postgres://postgres:%s@%s/cloudminati?sslmode=disable", dbPassword, port)
	return l, waitFor(ctx, 2*time.Minute, func() error {
		p, err := pgxpool.New(ctx, l.dbURL)
		if err != nil {
			return err
		}
		defer p.Close()
		return p.Ping(ctx)
	})
}

func (l *lab) close(ctx context.Context) {
	for _, c := range l.containers {
		_, _ = docker(ctx, "rm", "-f", c)
	}
	_, _ = docker(ctx, "network", "rm", l.name)
}

func (l *lab) env() []string {
	return []string{
		"-e", fmt.Sprintf("CLOUDMINATI_DATABASE_URL=postgres://postgres@%s-pg:5432/cloudminati?sslmode=disable", l.name),
		"-e", "CLOUDMINATI_DATABASE_PASSWORD=" + dbPassword,
		"-e", "CLOUDMINATI_KEK=" + l.kek,
		"-e", "CLOUDMINATI_BOOTSTRAP_ADMIN_EMAIL=" + adminEmail,
		"-e", "CLOUDMINATI_BOOTSTRAP_ADMIN_PASSWORD=" + adminPassword,
		"-e", "CLOUDMINATI_SYNTHETIC_PROVIDER=true",
		"-e", "CLOUDMINATI_COOKIE_SECURE=false",
	}
}

// migrate runs "cloudminati migrate" with the image and returns its output.
func (l *lab) migrate(ctx context.Context, image string) (string, error) {
	args := append([]string{"run", "--rm", "--network", l.name}, l.env()...)
	return docker(ctx, append(args, image, "migrate")...)
}

// instance is a running server with every role.
type instance struct {
	container string
	web       string
	ingest    string
}

func (l *lab) start(ctx context.Context, image, tag string) (*instance, error) {
	name := l.name + "-" + tag
	args := append([]string{"run", "-d", "--name", name, "--network", l.name,
		"-p", "127.0.0.1::8080", "-p", "127.0.0.1::8081"}, l.env()...)
	if _, err := docker(ctx, append(args, image, "server", "--roles", "web,ingest,worker")...); err != nil {
		return nil, err
	}
	l.containers = append(l.containers, name)
	in := &instance{container: name}
	for port, dst := range map[string]*string{"8080/tcp": &in.web, "8081/tcp": &in.ingest} {
		hp, err := docker(ctx, "port", name, port)
		if err != nil {
			return nil, err
		}
		*dst = "http://" + strings.Split(hp, "\n")[0]
	}
	err := waitFor(ctx, 2*time.Minute, func() error {
		resp, err := http.Get(in.web + "/healthz")
		if err != nil {
			return err
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("healthz: %d", resp.StatusCode)
		}
		return nil
	})
	if err != nil {
		logs, _ := docker(ctx, "logs", "--tail", "30", name)
		return nil, fmt.Errorf("%s did not start: %w\n%s", image, err, logs)
	}
	return in, nil
}

func (l *lab) stop(ctx context.Context, in *instance) error {
	_, err := docker(ctx, "stop", "-t", "30", in.container)
	return err
}

// refuses checks that the image does not start a server on the database and says why.
func (l *lab) refuses(ctx context.Context, image string) error {
	name := l.name + "-refused"
	args := append([]string{"run", "--rm", "--name", name, "--network", l.name}, l.env()...)
	tctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	defer func() { _, _ = docker(context.WithoutCancel(ctx), "rm", "-f", name) }()
	out, err := docker(tctx, append(args, image, "server", "--roles", "web,ingest,worker")...)
	if tctx.Err() != nil {
		return fmt.Errorf("%s kept running on a newer schema", image)
	}
	if err == nil {
		return fmt.Errorf("%s exited without error on a newer schema: %s", image, out)
	}
	if !strings.Contains(err.Error(), "newer") {
		return fmt.Errorf("%s failed for another reason: %w", image, err)
	}
	return nil
}

func waitFor(ctx context.Context, limit time.Duration, f func() error) error {
	deadline := time.Now().Add(limit)
	for {
		err := f()
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

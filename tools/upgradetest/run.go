package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

func run(ctx context.Context, log *slog.Logger, from, to string, keep bool) (err error) {
	l, err := newLab(ctx)
	if l != nil && !keep {
		defer l.close(context.WithoutCancel(ctx))
	}
	if err != nil {
		return err
	}
	pool, err := pgxpool.New(ctx, l.dbURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	log.Info("installing the old version", "image", from)
	if _, err := l.migrate(ctx, from); err != nil {
		return fmt.Errorf("old migrate: %w", err)
	}
	old, err := l.start(ctx, from, "old")
	if err != nil {
		return err
	}
	if err := seed(ctx, old, pool); err != nil {
		return fmt.Errorf("seed: %w", err)
	}
	views, err := apiViews(ctx, old)
	if err != nil {
		return err
	}
	if err := l.stop(ctx, old); err != nil {
		return err
	}
	rows, err := saveSnapshot(ctx, pool)
	if err != nil {
		return err
	}
	log.Info("old data saved", "rows", rows, "resources", views.Overview["resources"])

	log.Info("upgrading", "image", to)
	if _, err := l.migrate(ctx, to); err != nil {
		return fmt.Errorf("new migrate: %w", err)
	}
	problems, err := compare(ctx, pool)
	if err != nil {
		return err
	}
	if len(problems) > 0 {
		return fmt.Errorf("data lost or changed by the upgrade:\n  %s", strings.Join(problems, "\n  "))
	}
	if err := dropSnapshot(ctx, pool); err != nil {
		return err
	}
	log.Info("every old row is still there")

	if _, err := l.migrate(ctx, from); err == nil || !strings.Contains(err.Error(), "newer") {
		return fmt.Errorf("old migrate on the newer schema: want a refusal, got %v", err)
	}
	if err := l.refuses(ctx, from); err != nil {
		return err
	}
	log.Info("the old version refuses the newer schema")

	cur, err := l.start(ctx, to, "new")
	if err != nil {
		return err
	}
	got, err := apiViews(ctx, cur)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(got, views) {
		return fmt.Errorf("the new version serves other data:\n before %+v\n after  %+v", views, got)
	}
	c, err := login(ctx, cur.web)
	if err != nil {
		return err
	}
	var accs []idJSON
	if err := c.do(ctx, "GET", "/api/accounts?status=active", nil, &accs); err != nil {
		return err
	}
	if len(accs) == 0 {
		return fmt.Errorf("no active account after the upgrade")
	}
	if err := c.sync(ctx, accs[0].ID); err != nil {
		return fmt.Errorf("sync after the upgrade: %w", err)
	}
	log.Info("the new version serves the same data and syncs")
	return nil
}

// views is what a user sees: totals, users and agents.
type views struct {
	Overview map[string]any
	Users    []string
	Agents   []string
}

func apiViews(ctx context.Context, in *instance) (views, error) {
	var v views
	c, err := login(ctx, in.web)
	if err != nil {
		return v, err
	}
	var ov map[string]json.RawMessage
	if err := c.do(ctx, "GET", "/api/overview", nil, &ov); err != nil {
		return v, err
	}
	v.Overview = map[string]any{}
	for _, k := range []string{"clients", "projects", "accounts", "pending_accounts", "resources", "types", "providers"} {
		var x any
		if err := json.Unmarshal(ov[k], &x); err != nil {
			return v, fmt.Errorf("overview %s: %w", k, err)
		}
		v.Overview[k] = x
	}
	var users []struct {
		Email string `json:"email"`
		Role  string `json:"role"`
	}
	if err := c.do(ctx, "GET", "/api/users", nil, &users); err != nil {
		return v, err
	}
	for _, u := range users {
		v.Users = append(v.Users, u.Email+" "+u.Role)
	}
	var agents []struct {
		Name       string `json:"name"`
		ResourceID *int64 `json:"resource_id"`
	}
	if err := c.do(ctx, "GET", "/api/agents", nil, &agents); err != nil {
		return v, err
	}
	for _, a := range agents {
		v.Agents = append(v.Agents, fmt.Sprintf("%s %v", a.Name, a.ResourceID != nil))
	}
	return v, nil
}

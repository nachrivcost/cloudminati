package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// client calls the API as the bootstrap administrator.
type client struct {
	base string
	http *http.Client
	csrf string
}

func login(ctx context.Context, base string) (*client, error) {
	jar, _ := cookiejar.New(nil)
	c := &client{base: base, http: &http.Client{Jar: jar, Timeout: time.Minute}}
	var me struct {
		CSRFToken string `json:"csrf_token"`
	}
	if err := c.do(ctx, "POST", "/api/auth/login", map[string]string{"email": adminEmail, "password": adminPassword}, &me); err != nil {
		return nil, fmt.Errorf("login: %w", err)
	}
	c.csrf = me.CSRFToken
	return c, nil
}

func (c *client) do(ctx context.Context, method, path string, body, out any) error {
	return call(ctx, c.http, method, c.base+path, c.csrf, "", body, out)
}

func call(ctx context.Context, hc *http.Client, method, url, csrf, bearer string, body, out any) error {
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, url, &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %d %s", method, url, resp.StatusCode, b)
	}
	if out != nil && len(b) > 0 {
		return json.Unmarshal(b, out)
	}
	return nil
}

type idJSON struct {
	ID int64 `json:"id"`
}

// seed fills the old instance through its API: hierarchy, a discovery source, synced synthetic
// accounts with change history, a second user and a host agent with an inventory.
func seed(ctx context.Context, in *instance, pool *pgxpool.Pool) error {
	c, err := login(ctx, in.web)
	if err != nil {
		return err
	}
	var cl, pr, pr2 idJSON
	if err := c.do(ctx, "POST", "/api/clients", map[string]string{"name": "Upgrade client"}, &cl); err != nil {
		return err
	}
	if err := c.do(ctx, "POST", fmt.Sprintf("/api/clients/%d/projects", cl.ID), map[string]string{"name": "Upgrade project"}, &pr); err != nil {
		return err
	}
	if err := c.do(ctx, "POST", fmt.Sprintf("/api/clients/%d/projects", cl.ID), map[string]string{"name": "Second project"}, &pr2); err != nil {
		return err
	}
	var conns []struct {
		ID       int64  `json:"id"`
		Provider string `json:"provider"`
	}
	if err := c.do(ctx, "GET", "/api/connections", nil, &conns); err != nil {
		return err
	}
	var conn int64
	for _, x := range conns {
		if x.Provider == "synthetic" {
			conn = x.ID
		}
	}
	if conn == 0 {
		return fmt.Errorf("no synthetic connection: %v", conns)
	}
	var src idJSON
	body := map[string]any{"kind": "synthetic_org", "external_id": "syn-org", "name": "Synthetic org", "connection_id": conn}
	if err := c.do(ctx, "POST", "/api/discovery-sources", body, &src); err != nil {
		return err
	}
	if err := c.do(ctx, "POST", fmt.Sprintf("/api/discovery-sources/%d/run", src.ID), map[string]any{}, nil); err != nil {
		return err
	}
	var pending []idJSON
	err = waitFor(ctx, 3*time.Minute, func() error {
		if err := c.do(ctx, "GET", "/api/accounts?status=pending", nil, &pending); err != nil {
			return err
		}
		if len(pending) < 10 {
			return fmt.Errorf("discovery found %d accounts", len(pending))
		}
		return nil
	})
	if err != nil {
		return err
	}
	ids := []int64{pending[0].ID, pending[1].ID, pending[2].ID, pending[3].ID}
	if err := c.do(ctx, "POST", "/api/accounts/assign", map[string]any{"account_ids": ids, "project_id": pr.ID}, nil); err != nil {
		return err
	}
	if err := c.do(ctx, "POST", fmt.Sprintf("/api/accounts/%d/assign", pending[4].ID), map[string]any{"project_id": pr2.ID}, nil); err != nil {
		return err
	}
	ids = append(ids, pending[4].ID)
	if err := waitIdle(ctx, pool); err != nil {
		return err
	}
	// A second sync of each account records changes against the first one.
	for _, id := range ids[:2] {
		if err := c.sync(ctx, id); err != nil {
			return err
		}
	}
	// Moving an account keeps a move in its history.
	if err := c.do(ctx, "POST", fmt.Sprintf("/api/accounts/%d/assign", ids[3]), map[string]any{"project_id": pr2.ID}, nil); err != nil {
		return err
	}
	user := map[string]string{"email": "user@example.com", "display_name": "Plain user", "role": "user", "password": "another long password"}
	if err := c.do(ctx, "POST", "/api/users", user, nil); err != nil {
		return err
	}
	if err := seedAgent(ctx, c, in, pool); err != nil {
		return err
	}
	return waitIdle(ctx, pool)
}

func (c *client) sync(ctx context.Context, accountID int64) error {
	var run struct {
		ID     int64  `json:"id"`
		Status string `json:"status"`
	}
	if err := c.do(ctx, "POST", fmt.Sprintf("/api/accounts/%d/sync", accountID), map[string]any{}, &run); err != nil {
		return err
	}
	return waitFor(ctx, 3*time.Minute, func() error {
		if err := c.do(ctx, "GET", fmt.Sprintf("/api/sync-runs/%d", run.ID), nil, &run); err != nil {
			return err
		}
		switch run.Status {
		case "completed", "partial":
			return nil
		case "error", "cancelled":
			return fmt.Errorf("sync %d ended %s", run.ID, run.Status)
		}
		return fmt.Errorf("sync %d still %s", run.ID, run.Status)
	})
}

// seedAgent registers a host agent, sends one report and links it to a synced VM.
func seedAgent(ctx context.Context, c *client, in *instance, pool *pgxpool.Pool) error {
	var ag struct {
		ID    int64  `json:"id"`
		Token string `json:"token"`
	}
	if err := c.do(ctx, "POST", "/api/agents", map[string]string{"kind": "host", "name": "upgrade-host"}, &ag); err != nil {
		return err
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	report := map[string]any{
		"schema":        1,
		"report_id":     fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:]),
		"agent_version": "upgrade-test",
		"kind":          "host",
		"collected_at":  time.Now().UTC().Add(-time.Minute),
		"host":          map[string]any{"hostname": "upgrade-host", "os_name": "Debian GNU/Linux", "os_version": "12"},
		"packages": []map[string]string{
			{"ecosystem": "deb", "name": "openssl", "version": "3.0.15-1~deb12u1", "kind": "os_package"},
			{"ecosystem": "python", "name": "python", "version": "3.11.2", "kind": "runtime"},
		},
	}
	if err := call(ctx, http.DefaultClient, "POST", in.ingest+"/agent/v1/report", "", ag.Token, report, nil); err != nil {
		return err
	}
	var vm int64
	err := pool.QueryRow(ctx, `SELECT id FROM resources WHERE normalized_type = 'vm' AND deleted_at IS NULL
		ORDER BY id LIMIT 1`).Scan(&vm)
	if err != nil {
		return fmt.Errorf("find a VM: %w", err)
	}
	return c.do(ctx, "PUT", fmt.Sprintf("/api/agents/%d/resource", ag.ID), map[string]any{"resource_id": vm}, nil)
}

// waitIdle waits until no job is due or running, so that a snapshot does not race the workers.
func waitIdle(ctx context.Context, pool *pgxpool.Pool) error {
	return waitFor(ctx, 5*time.Minute, func() error {
		var n int
		err := pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE state = 'running'
			OR (state IN ('available', 'retryable') AND scheduled_at <= now())`).Scan(&n)
		if err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("%d jobs still due or running", n)
		}
		return nil
	})
}

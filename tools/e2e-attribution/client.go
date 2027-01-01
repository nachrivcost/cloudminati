package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"time"
)

// client calls the Cloudminati API as an administrator.
type client struct {
	base string
	http *http.Client
	csrf string
}

func login(ctx context.Context, base, email, password string) (*client, error) {
	jar, _ := cookiejar.New(nil)
	c := &client{base: base, http: &http.Client{Jar: jar, Timeout: time.Minute}}
	var me struct {
		CSRFToken string `json:"csrf_token"`
	}
	if err := c.do(ctx, "POST", "/api/auth/login", map[string]string{"email": email, "password": password}, &me); err != nil {
		return nil, fmt.Errorf("login: %w", err)
	}
	c.csrf = me.CSRFToken
	return c, nil
}

func (c *client) do(ctx context.Context, method, path string, body, out any) error {
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.csrf != "" {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %d %s", method, path, resp.StatusCode, b)
	}
	if out != nil && len(b) > 0 {
		return json.Unmarshal(b, out)
	}
	return nil
}

type account struct {
	ID         int64  `json:"id"`
	Provider   string `json:"provider"`
	ExternalID string `json:"external_id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
}

func (c *client) account(ctx context.Context, id int64) (account, error) {
	var a account
	return a, c.do(ctx, "GET", fmt.Sprintf("/api/accounts/%d", id), nil, &a)
}

// sync runs a manual sync of the account and waits for it to finish.
func (c *client) sync(ctx context.Context, accountID int64) error {
	var run struct {
		ID     int64  `json:"id"`
		Status string `json:"status"`
	}
	if err := c.do(ctx, "POST", fmt.Sprintf("/api/accounts/%d/sync", accountID), map[string]any{}, &run); err != nil {
		return err
	}
	for {
		switch run.Status {
		case "completed", "partial":
			return nil
		case "error", "cancelled":
			return fmt.Errorf("sync %d ended %s", run.ID, run.Status)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
		if err := c.do(ctx, "GET", fmt.Sprintf("/api/sync-runs/%d", run.ID), nil, &run); err != nil {
			return err
		}
	}
}

// resourceID finds a resource of the account by native id, deleted or not.
func (c *client) resourceID(ctx context.Context, acc account, nativeID string) (int64, bool, error) {
	var page struct {
		Results []struct {
			ResourceID int64  `json:"resource_id"`
			NativeID   string `json:"native_id"`
			Account    struct {
				ID int64 `json:"id"`
			} `json:"account"`
		} `json:"results"`
	}
	q := url.QueryEscape(nativeID + " deleted:true account:" + acc.ExternalID)
	if err := c.do(ctx, "GET", "/api/search?limit=50&q="+q, nil, &page); err != nil {
		return 0, false, err
	}
	for _, r := range page.Results {
		if r.NativeID == nativeID && r.Account.ID == acc.ID {
			return r.ResourceID, true, nil
		}
	}
	return 0, false, nil
}

func (c *client) events(ctx context.Context, resourceID int64) ([]event, error) {
	var page struct {
		Events []event `json:"events"`
	}
	err := c.do(ctx, "GET", fmt.Sprintf("/api/resources/%d/events", resourceID), nil, &page)
	return page.Events, err
}

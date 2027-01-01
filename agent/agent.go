// Package agent implements the metadata collector run by cloudminati-agent. The agent
// only makes outgoing HTTPS requests and never listens on a port.
package agent

import (
	"bytes"
	"compress/gzip"
	"context"
	cryptorand "crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
)

// Version is the agent version, set at build time.
var Version = "dev"

// Collector fills the body of a report: host data, packages, containers or workloads.
type Collector interface {
	Collect(ctx context.Context, r *agentapi.Report) error
}

// Agent builds and sends reports.
type Agent struct {
	cfg Config
	// restricted is set from Check and declared in every report.
	restricted bool
	collector  Collector
	client     *http.Client
	log        *slog.Logger
	now        func() time.Time
	newID      func() string
	sleep      func(ctx context.Context, d time.Duration) error
}

// New returns an Agent. The HTTP client verifies the server certificate against the system roots
// and, when configured, a private CA.
func New(cfg Config, c Collector, log *slog.Logger) (*Agent, error) {
	roots, err := x509.SystemCertPool()
	if err != nil {
		roots = x509.NewCertPool()
	}
	if cfg.CAFile != "" {
		pem, err := os.ReadFile(cfg.CAFile)
		if err != nil {
			return nil, fmt.Errorf("read CA bundle: %w", err)
		}
		if !roots.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("%s has no PEM certificate", cfg.CAFile)
		}
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	return &Agent{
		cfg: cfg, collector: c, log: log, now: time.Now, newID: newUUID, sleep: sleep,
		client: &http.Client{Transport: tr, Timeout: 2 * time.Minute},
	}, nil
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// SetRestricted declares the restricted mode in the reports.
func (a *Agent) SetRestricted(r bool) { a.restricted = r }

// Build collects one report.
func (a *Agent) Build(ctx context.Context) (agentapi.Report, error) {
	r := agentapi.Report{
		Schema: agentapi.SchemaVersion, ReportID: a.newID(), AgentVersion: Version, Kind: a.cfg.Kind,
		CollectedAt: a.now().UTC().Truncate(time.Second), Restricted: a.restricted,
	}
	if err := a.collector.Collect(ctx, &r); err != nil {
		return agentapi.Report{}, err
	}
	if !a.cfg.ReportPaths {
		for i := range r.Packages {
			r.Packages[i].Location = ""
		}
	}
	n, err := fit(&r, agentapi.MaxCompressed, agentapi.MaxUncompressed)
	if err != nil {
		return agentapi.Report{}, err
	}
	if n > 0 {
		a.log.Warn("items over the limits of a report were left out", "count", n)
	}
	return r, nil
}

// DryRun writes the report it would send, exactly as sent before compression.
func (a *Agent) DryRun(ctx context.Context, w io.Writer) error {
	r, err := a.Build(ctx)
	if err != nil {
		return err
	}
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, body, "", "  "); err != nil {
		return err
	}
	out.WriteByte('\n')
	_, err = w.Write(out.Bytes())
	return err
}

// Run reports after a random start delay and then every interval, until ctx ends.
func (a *Agent) Run(ctx context.Context) error {
	if err := a.sleep(ctx, random(a.cfg.StartDelay)); err != nil {
		return nil
	}
	for {
		a.reportWithRetry(ctx)
		next := a.cfg.Interval - a.cfg.Jitter + random(2*a.cfg.Jitter)
		if err := a.sleep(ctx, next); err != nil {
			return nil
		}
	}
}

// Retries of one report: transient failures back off from 1 min up to 30 min, and give up when
// the next report is due anyway.
const (
	firstBackoff = time.Minute
	maxBackoff   = 30 * time.Minute
)

func (a *Agent) reportWithRetry(ctx context.Context) {
	r, err := a.Build(ctx)
	if err != nil {
		a.log.Error("collect", "err", err)
		return
	}
	deadline := a.now().Add(a.cfg.Interval / 2)
	backoff := firstBackoff
	for {
		wait, err := a.Send(ctx, r)
		if err == nil {
			return
		}
		if wait == 0 {
			a.log.Error("report rejected; next attempt with the next report", "err", err)
			return
		}
		if wait < 0 {
			wait = backoff/2 + random(backoff/2)
			backoff = min(2*backoff, maxBackoff)
		}
		if a.now().Add(wait).After(deadline) {
			a.log.Error("report not delivered; next attempt with the next report", "err", err)
			return
		}
		a.log.Warn("report failed; retrying", "err", err, "in", wait.Round(time.Second).String())
		if a.sleep(ctx, wait) != nil {
			return
		}
	}
}

// Send delivers one report: to the bucket when one is configured, else to the instance. On
// failure, wait says when to retry: the server's Retry-After, -1 to back off, or 0 for a
// rejection that retrying will not fix.
func (a *Agent) Send(ctx context.Context, r agentapi.Report) (wait time.Duration, err error) {
	body, err := json.Marshal(r)
	if err != nil {
		return 0, err
	}
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	if _, err := zw.Write(body); err != nil {
		return 0, err
	}
	if err := zw.Close(); err != nil {
		return 0, err
	}
	if a.cfg.Bucket != nil {
		if err := a.putReport(ctx, r, gz.Bytes()); err != nil {
			return -1, err
		}
		a.log.Info("report written", "report_id", r.ReportID, "bucket", a.cfg.Bucket.String(), "key", mailboxKey(r), "bytes", gz.Len())
		return 0, nil
	}
	size := gz.Len() // the request drains the buffer
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.IngestURL.JoinPath("agent/v1/report").String(), &gz)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	req.Header.Set("Authorization", "Bearer "+a.cfg.Token)
	req.Header.Set("User-Agent", "cloudminati-agent/"+Version)
	resp, err := a.client.Do(req)
	if err != nil {
		return -1, err
	}
	defer func() { _ = resp.Body.Close() }()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	switch {
	case resp.StatusCode == http.StatusOK:
		var res struct {
			Outcome string `json:"outcome"`
		}
		if err := json.Unmarshal(msg, &res); err != nil || res.Outcome == "" {
			return 0, errors.New("the answer is not from a Cloudminati agent endpoint: check CLOUDMINATI_INGEST_URL")
		}
		a.log.Info("report sent", "report_id", r.ReportID, "outcome", res.Outcome, "packages", len(r.Packages),
			"containers", len(r.Containers), "workloads", len(r.Workloads), "bytes", size)
		return 0, nil
	case resp.StatusCode == http.StatusTooManyRequests:
		s, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
		return max(time.Duration(s)*time.Second, firstBackoff), errors.New("rate limited")
	case resp.StatusCode >= 500:
		return -1, fmt.Errorf("server error %d", resp.StatusCode)
	default:
		return 0, fmt.Errorf("status %d: %s", resp.StatusCode, bytes.TrimSpace(msg))
	}
}

func random(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	return rand.N(d) //nolint:gosec // spreading reports in time needs no secrecy
}

// newUUID returns a random (version 4) UUID.
func newUUID() string {
	b := make([]byte, 16)
	_, _ = cryptorand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

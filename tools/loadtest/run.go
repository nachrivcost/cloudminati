package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type runOptions struct {
	URL, Email, Password string
	Users                int
	Duration             time.Duration
	Out                  string
	Scan, Binary         string
}

// mix is the query mix: 40 % IP or CIDR, 15 % FQDN, 20 % name, 15 %
// managed version, 10 % software; attr: and cert: are added on top.
var mix = []struct {
	kind   string
	weight int
}{{"ip", 30}, {"cidr", 10}, {"fqdn", 15}, {"name", 20}, {"version", 15}, {"software", 10}, {"attr", 5}, {"cert", 5}}

var (
	versionQueries  = []string{"postgresql 15", "postgresql < 14", "postgresql >= 16.2", "mysql 8", "mysql 8.0", "kubernetes 1.30"}
	softwareQueries = []string{
		"php 7.4", "php >= 8.2", "python 3.12", "nodejs < 20", "java 17", "openssl 3.0", "openssl < 3", "openssl-libs >= 3.5",
		"symfony/http-kernel < 6", "symfony/http-kernel ^6.4", "django >=5,<6", "flask 3", "express ^4.21", "lodash < 4.17.21",
		"org.apache.logging.log4j:log4j-core < 2.17", "software:curl", "golang.org/x/net < v0.38.0", "laravel/framework ^11",
	}
)

type samples struct {
	ips, cidrs, fqdns, names []string
}

func sample(ctx context.Context, pool *pgxpool.Pool) (samples, error) {
	var s samples
	q := func(sql string) ([]string, error) {
		r, err := pool.Query(ctx, sql)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(r, pgx.RowTo[string])
	}
	var err error
	if s.ips, err = q("SELECT host(ip) FROM resource_ips TABLESAMPLE SYSTEM (1) WHERE active LIMIT 2000"); err != nil {
		return s, err
	}
	if len(s.ips) == 0 {
		if s.ips, err = q("SELECT host(ip) FROM resource_ips WHERE active LIMIT 2000"); err != nil {
			return s, err
		}
	}
	if s.cidrs, err = q("SELECT DISTINCT network(set_masklen(ip, 24))::text FROM resource_ips WHERE active LIMIT 300"); err != nil {
		return s, err
	}
	if s.fqdns, err = q("SELECT fqdn FROM resource_fqdns WHERE active LIMIT 1000"); err != nil {
		return s, err
	}
	if s.names, err = q("SELECT DISTINCT name FROM resources WHERE deleted_at IS NULL AND name <> '' LIMIT 500"); err != nil {
		return s, err
	}
	if len(s.ips) == 0 || len(s.names) == 0 {
		return s, fmt.Errorf("no resources to sample: wait for the first syncs")
	}
	return s, nil
}

func (s samples) query(kind string, rng *rand.Rand) string {
	pick := func(l []string) string { return l[rng.IntN(len(l))] }
	switch kind {
	case "ip":
		return pick(s.ips)
	case "cidr":
		if len(s.cidrs) == 0 {
			return pick(s.ips)
		}
		return pick(s.cidrs)
	case "fqdn":
		if len(s.fqdns) == 0 {
			return "*.db.synthetic.example"
		}
		if rng.IntN(4) == 0 {
			f := pick(s.fqdns)
			return "*." + f[strings.Index(f, ".")+1:]
		}
		return pick(s.fqdns)
	case "name":
		n := pick(s.names)
		if rng.IntN(2) == 0 && len(n) > 6 {
			return n[:len(n)-2]
		}
		return n
	case "version":
		return pick(versionQueries)
	case "attr":
		return pick(attrQueries)
	case "cert":
		return pick(certQueries)
	}
	return pick(softwareQueries)
}

type obs struct {
	at     time.Time
	kind   string
	q      string
	ms     float64
	status int
	total  int64
}

// runLoad searches with Users concurrent users while the scheduler keeps syncing, samples the sync
// age every minute and writes the report.
func runLoad(ctx context.Context, pool *pgxpool.Pool, o runOptions, log *slog.Logger) error {
	if o.Duration > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.Duration)
		defer cancel()
	}
	smp, err := sample(ctx, pool)
	if err != nil {
		return err
	}
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 30 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: o.Users * 2}}
	if err := login(ctx, client, o); err != nil {
		return err
	}
	start := time.Now()
	var mu sync.Mutex
	var all []obs
	record := func(ob obs) {
		mu.Lock()
		all = append(all, ob)
		mu.Unlock()
	}
	total := 0
	for _, m := range mix {
		total += m.weight
	}
	var wg sync.WaitGroup
	for u := range o.Users {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rng := rand.New(rand.NewPCG(uint64(u), uint64(start.UnixNano()))) //nolint:gosec // load mix, not security
			for ctx.Err() == nil {
				n, kind := rng.IntN(total), ""
				for _, m := range mix {
					if n < m.weight {
						kind = m.kind
						break
					}
					n -= m.weight
				}
				q := smp.query(kind, rng)
				ob := search(ctx, client, o.URL, q)
				ob.kind = kind
				if ctx.Err() == nil {
					record(ob)
				}
				// Think time: a person reads the results before searching again.
				select {
				case <-ctx.Done():
				case <-time.After(time.Duration(500+rng.IntN(1500)) * time.Millisecond):
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		overviewLoop(ctx, client, o.URL, record)
	}()
	if o.Scan != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			scanLoop(ctx, pool, o, record, log)
		}()
	}
	ages := monitor(ctx, pool, o.Out, log)
	wg.Wait()
	return report(o, start, all, <-ages, log)
}

func login(ctx context.Context, c *http.Client, o runOptions) error {
	body, _ := json.Marshal(map[string]string{"email": o.Email, "password": o.Password})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, o.URL+"/api/auth/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("login: HTTP %d", resp.StatusCode)
	}
	return nil
}

func search(ctx context.Context, c *http.Client, base, q string) obs {
	ob := obs{at: time.Now(), q: q}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/search?q="+url.QueryEscape(q), nil)
	t := time.Now()
	resp, err := c.Do(req)
	if err != nil {
		ob.ms, ob.status = float64(time.Since(t).Microseconds())/1000, 0
		return ob
	}
	var page struct {
		Total int64 `json:"total"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&page)
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	ob.ms, ob.status, ob.total = float64(time.Since(t).Microseconds())/1000, resp.StatusCode, page.Total
	return ob
}

// overviewLoop opens the home page once a minute, to measure the global overview.
func overviewLoop(ctx context.Context, c *http.Client, base string, record func(obs)) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/overview", nil)
		t := time.Now()
		resp, err := c.Do(req)
		ob := obs{at: t, kind: "overview", q: "/api/overview"}
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			ob.status = resp.StatusCode
		}
		ob.ms = float64(time.Since(t).Microseconds()) / 1000
		if ctx.Err() != nil {
			return
		}
		record(ob)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// scanLoop scans the listed images one after another, over and over, with the server binary, as
// the background scanner would. Each image goes back to pending first, or the binary would
// only read the stored result.
func scanLoop(ctx context.Context, pool *pgxpool.Pool, o runOptions, record func(obs), log *slog.Logger) {
	refs, err := readList(o.Scan)
	if err != nil {
		log.Error("scan list", "err", err)
		return
	}
	for i := 0; len(refs) > 0; i++ {
		ref := refs[i%len(refs)]
		if ctx.Err() != nil {
			return
		}
		if _, digest, ok := strings.Cut(ref, "@"); ok {
			if _, err := pool.Exec(ctx, "UPDATE images SET scan_status = 'pending' WHERE digest = $1 AND registry <> 'local' AND agent_id IS NULL", digest); err != nil {
				log.Warn("scan reset", "ref", ref, "err", err)
			}
		}
		t := time.Now()
		out, err := exec.CommandContext(ctx, o.Binary, "scan", ref).CombinedOutput() //nolint:gosec // test tool, refs from the operator
		status := 200
		if err != nil {
			status = 500
			log.Warn("scan", "ref", ref, "err", err, "out", string(out))
		}
		record(obs{at: t, kind: "scan", q: ref, ms: float64(time.Since(t).Milliseconds()), status: status})
	}
}

type agePoint struct {
	at                     time.Time
	maxAgeMin              float64
	maxCompletedMin        float64
	never, late, queued    int64
	accounts, syncsLastMin int64
}

// monitor samples every minute the oldest successful sync among active accounts.
func monitor(ctx context.Context, pool *pgxpool.Pool, out string, log *slog.Logger) <-chan []agePoint {
	ch := make(chan []agePoint, 1)
	go func() {
		var pts []agePoint
		f, err := os.Create(out + "-sync.csv") //nolint:gosec // path chosen by the operator
		if err == nil {
			_, _ = fmt.Fprintln(f, "time,accounts,never_synced,max_age_min,max_age_completed_min,older_than_60,queued_syncs,syncs_last_min")
			defer func() { _ = f.Close() }()
		}
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			var p agePoint
			p.at = time.Now()
			// A partial sync refreshes all but the failed scopes, so it counts as data age; the
			// last fully completed one is reported too.
			err := pool.QueryRow(context.WithoutCancel(ctx), `WITH last AS (
					SELECT a.id, a.last_sync_at,
						(SELECT max(r.finished_at) FROM sync_runs r WHERE r.account_id = a.id AND r.status IN ('completed', 'partial')) AS any_at
					FROM cloud_accounts a WHERE a.status = 'active')
				SELECT count(*),
					count(*) FILTER (WHERE any_at IS NULL),
					coalesce(extract(epoch FROM now() - min(any_at)) / 60, 0),
					coalesce(extract(epoch FROM now() - min(last_sync_at)) / 60, 0),
					count(*) FILTER (WHERE any_at < now() - interval '60 minutes'),
					(SELECT count(*) FROM river_job WHERE kind = 'sync_account' AND state IN ('available', 'scheduled', 'retryable')),
					(SELECT count(*) FROM sync_runs WHERE finished_at > now() - interval '1 minute')
				FROM last`).Scan(&p.accounts, &p.never, &p.maxAgeMin, &p.maxCompletedMin, &p.late, &p.queued, &p.syncsLastMin)
			if err != nil {
				log.Warn("monitor", "err", err)
			} else {
				pts = append(pts, p)
				if f != nil {
					_, _ = fmt.Fprintf(f, "%s,%d,%d,%.1f,%.1f,%d,%d,%d\n", p.at.Format(time.RFC3339), p.accounts, p.never, p.maxAgeMin, p.maxCompletedMin, p.late, p.queued, p.syncsLastMin)
				}
				log.Info("sync", "max_age_min", fmt.Sprintf("%.1f", p.maxAgeMin), "older_than_60", p.late, "never", p.never, "queued", p.queued, "syncs_last_min", p.syncsLastMin)
			}
			select {
			case <-ctx.Done():
				ch <- pts
				return
			case <-tick.C:
			}
		}
	}()
	return ch
}

func percentile(ms []float64, p float64) float64 {
	if len(ms) == 0 {
		return 0
	}
	s := slices.Clone(ms)
	slices.Sort(s)
	i := int(p*float64(len(s))+0.5) - 1
	return s[max(0, min(i, len(s)-1))]
}

func report(o runOptions, start time.Time, all []obs, ages []agePoint, log *slog.Logger) error {
	f, err := os.Create(o.Out + "-requests.csv")
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintln(f, "time,kind,ms,status,total,query")
	byKind := map[string][]float64{}
	errs := map[string]int{}
	var searches []float64
	for _, ob := range all {
		_, _ = fmt.Fprintf(f, "%s,%s,%.1f,%d,%d,%q\n", ob.at.Format(time.RFC3339Nano), ob.kind, ob.ms, ob.status, ob.total, ob.q)
		byKind[ob.kind] = append(byKind[ob.kind], ob.ms)
		if ob.status != http.StatusOK {
			errs[ob.kind]++
		}
		if ob.kind != "overview" && ob.kind != "scan" {
			searches = append(searches, ob.ms)
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Load test %s – %s (%s), %d users\n\n", start.Format(time.RFC3339), time.Now().Format(time.RFC3339), time.Since(start).Round(time.Second), o.Users)
	fmt.Fprintf(&b, "%-10s %8s %8s %8s %8s %8s %6s\n", "kind", "n", "p50 ms", "p95 ms", "p99 ms", "max ms", "errors")
	kinds := []string{"ip", "cidr", "fqdn", "name", "version", "software", "attr", "cert", "overview", "scan"}
	for _, k := range kinds {
		ms := byKind[k]
		if len(ms) == 0 {
			continue
		}
		fmt.Fprintf(&b, "%-10s %8d %8.0f %8.0f %8.0f %8.0f %6d\n", k, len(ms), percentile(ms, .5), percentile(ms, .95), percentile(ms, .99), slices.Max(ms), errs[k])
	}
	fmt.Fprintf(&b, "%-10s %8d %8.0f %8.0f %8.0f\n\n", "searches", len(searches), percentile(searches, .5), percentile(searches, .95), percentile(searches, .99))
	worst, worstCompleted, late, counted := 0.0, 0.0, int64(0), 0
	for _, p := range ages {
		if p.never == 0 {
			worst, worstCompleted, late, counted = max(worst, p.maxAgeMin), max(worstCompleted, p.maxCompletedMin), max(late, p.late), counted+1
		}
	}
	fmt.Fprintf(&b, "Sync age (samples after every account synced once: %d of %d): max %.1f min (completed or partial), %.1f min (completed only), max accounts older than 60 min %d\n",
		counted, len(ages), worst, worstCompleted, late)
	fmt.Fprintf(&b, "Targets: search p95 < 2000 ms, max sync age < 60 min\n")
	log.Info("report written", "file", o.Out+"-report.txt")
	fmt.Print(b.String())
	return os.WriteFile(o.Out+"-report.txt", []byte(b.String()), 0o600)
}

// readList reads one value per line, skipping blank lines and # comments.
func readList(path string) ([]string, error) {
	f, err := os.Open(path) //nolint:gosec // test tool, path from the operator
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if l := strings.TrimSpace(sc.Text()); l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	return out, sc.Err()
}

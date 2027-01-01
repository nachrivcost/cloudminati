package agents_test

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
	"github.com/nachrivcost/cloudminati/internal/agents"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/dbtest"
	"github.com/nachrivcost/cloudminati/internal/queue"
	"github.com/nachrivcost/cloudminati/internal/scanner"
)

func count(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func uuid(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

// TestRejectionIsShort: the reason of a rejection quotes the report, and it is logged and stored.
func TestRejectionIsShort(t *testing.T) {
	r := hostReport(uuid(1), time.Now())
	r.Containers[0].Image = strings.Repeat("a", 1<<20)
	if err := agents.Validate(&r, agents.KindHost, time.Now()); err == nil || len(err.Error()) > 400 {
		t.Errorf("huge image reference: %.400v", err)
	}
	r = hostReport(uuid(1), time.Now())
	r.Kind = strings.Repeat("x", 1<<20)
	if err := agents.Validate(&r, agents.KindHost, time.Now()); err == nil || len(err.Error()) > 400 {
		t.Errorf("huge kind: %.400v", err)
	}
}

// stuck is a scanner that never answers for the images of one repository.
type stuck struct {
	agents.Requester
	repository string
	entered    chan struct{}
	release    chan struct{}
}

func (s stuck) RequestFor(ctx context.Context, agentID int64, ref scanner.Ref, tag string, queue bool) (int64, bool, error) {
	if ref.Repository == s.repository {
		s.entered <- struct{}{}
		<-s.release
	}
	return s.Requester.RequestFor(ctx, agentID, ref, tag, queue)
}

// TestOneAgentDoesNotBlockTheOthers: a slow, large report holds neither the place of the small ones
// nor a second place for its agent.
func TestOneAgentDoesNotBlockTheOthers(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	s := stuck{Requester: scanner.New(pool, nil, scanner.DefaultConfig(), slog.New(slog.DiscardHandler)), repository: "acme/slow",
		entered: make(chan struct{}, 1), release: make(chan struct{})}
	svc := agents.New(pool, s)
	h := agents.Handler(svc, slog.New(slog.DiscardHandler))
	_, slow, err := svc.Create(ctx, agents.KindHost, "slow", nil)
	if err != nil {
		t.Fatal(err)
	}
	pkgs := make([]agentapi.Package, 80_000)
	for i := range pkgs {
		pkgs[i] = agentapi.Package{Ecosystem: "deb", Name: fmt.Sprintf("package-%d", i), Version: "1", Kind: "os_package"}
	}
	large := hostReport(uuid(1), time.Now().Add(-time.Hour), pkgs...)
	large.Containers[0].Image = "docker.io/acme/slow@" + digestA
	done := make(chan int, 1)
	go func() { code, _ := post(t, h, slow, large, true); done <- code }()
	<-s.entered
	if code, body := post(t, h, slow, hostReport(uuid(2), time.Now()), true); code != http.StatusTooManyRequests {
		t.Errorf("a second report of the same agent: %d %s", code, body)
	}
	for i := range 6 {
		_, token, err := svc.Create(ctx, agents.KindHost, fmt.Sprintf("web-%d", i), nil)
		if err != nil {
			t.Fatal(err)
		}
		if code, body := post(t, h, token, hostReport(uuid(10+i), time.Now()), true); code != http.StatusOK {
			t.Errorf("report of another agent: %d %s", code, body)
		}
	}
	close(s.release)
	if code := <-done; code != http.StatusOK {
		t.Errorf("the large report: %d", code)
	}
}

// TestScanQueuePerAgent: a report with thousands of images leaves room in the scan queue for the
// others, and a revoked agent leaves nothing waiting.
func TestScanQueuePerAgent(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	jobs, err := queue.NewClient(pool, nil, queue.DefaultConfig(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	scans := scanner.New(pool, jobs, scanner.DefaultConfig(), slog.New(slog.DiscardHandler))
	svc := agents.New(pool, scans)
	a, _, err := svc.Create(ctx, agents.KindHost, "web-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	report := func(id, images int) agents.Report {
		r := hostReport(uuid(id), time.Now().Add(time.Duration(id-100)*time.Second))
		r.Containers = nil
		for i := range images {
			r.Containers = append(r.Containers, agentapi.Container{ID: fmt.Sprintf("%012x", i), Name: "c", State: "running",
				Image: fmt.Sprintf("mute.example.com/a/b@sha256:%064x", i)})
		}
		return r
	}
	if _, err := svc.Ingest(ctx, a.ID, report(1, 120)); err != nil {
		t.Fatal(err)
	}
	queued := func() int64 { return count(t, pool, "SELECT count(*) FROM river_job WHERE kind = 'scan_image'") }
	if n, all := queued(), count(t, pool, "SELECT count(*) FROM images"); n != 5 || all != 120 {
		t.Fatalf("%d scans queued of %d images, want 5 of 120", n, all)
	}
	if n, err := scans.QueueWaiting(ctx); err != nil || n != 0 {
		t.Fatalf("queued %d more with the share full, %v", n, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE images SET scan_status = 'scan_failed' WHERE id IN (SELECT id FROM images WHERE scan_queued_at IS NOT NULL LIMIT 2)"); err != nil {
		t.Fatal(err)
	}
	if n, err := scans.QueueWaiting(ctx); err != nil || n != 2 || queued() != 7 {
		t.Fatalf("queued %d after 2 ended (%d jobs), %v", n, queued(), err)
	}
	// Another agent still gets its own share.
	b, _, err := svc.Create(ctx, agents.KindHost, "web-2", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Ingest(ctx, b.ID, hostReport(uuid(500), time.Now())); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, "SELECT count(*) FROM images WHERE requested_by = $1 AND scan_queued_at IS NOT NULL", b.ID); n != 1 {
		t.Errorf("the image of another agent was not queued")
	}
	if _, err := svc.Revoke(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, "SELECT count(*) FROM images WHERE requested_by = $1 AND scan_status = 'pending'", a.ID); n != 0 {
		t.Errorf("%d images of a revoked agent still waiting", n)
	}
	if err := scans.Scan(ctx, 1<<40, false); err != nil {
		t.Errorf("scan of a removed image: %v", err)
	}
}

// TestLocalImagesFollowTheReport: the images built on a host go away with their containers.
func TestLocalImagesFollowTheReport(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	svc := agents.New(pool, scanner.New(pool, nil, scanner.DefaultConfig(), slog.New(slog.DiscardHandler)))
	a, _, err := svc.Create(ctx, agents.KindHost, "web-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		r := hostReport(uuid(i+1), time.Now().Add(time.Duration(i-10)*time.Minute))
		r.Privileged = true
		r.Containers = []agentapi.Container{{ID: "0123456789ab", Name: "app", Tag: "app:dev", State: "running", LocalImageID: fmt.Sprintf("sha256:%064x", i),
			Packages: []agentapi.Package{{Ecosystem: "npm", Name: "express", Version: "4.0.0", Kind: "library"}}}}
		if _, err := svc.Ingest(ctx, a.ID, r); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, pool, "SELECT count(*) FROM images WHERE agent_id = $1", a.ID); n != 1 {
		t.Errorf("%d local images kept, want the last one", n)
	}
}

// TestReportsAtOnce: reports with the same new packages in another order do not deadlock, and two
// agents of the same machine never share it.
func TestReportsAtOnce(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, "INSERT INTO normalized_types (id, label_es) VALUES ('vm', 'VM') ON CONFLICT DO NOTHING"); err != nil {
		t.Fatal(err)
	}
	acc := count(t, pool, "INSERT INTO cloud_accounts (provider, external_id, name, status) VALUES ('aws', '111111111111', 'a', 'pending') RETURNING id")
	svc := agents.New(pool, scanner.New(pool, nil, scanner.DefaultConfig(), slog.New(slog.DiscardHandler)))
	for round := range 5 {
		vm := count(t, pool, `INSERT INTO resources (account_id, provider, provider_type, normalized_type, native_id, name, region, scope_region, collector, content_hash, attributes)
			VALUES ($1, 'aws', 'aws.ec2.instance', 'vm', $2, 'web', 'r', 'r', 'c', '\x00', '{}') RETURNING id`, acc, fmt.Sprintf("i-%d", round))
		pkgs := make([]agentapi.Package, 3000)
		for i := range pkgs {
			pkgs[i] = agentapi.Package{Ecosystem: "npm", Name: fmt.Sprintf("p%d-%d", round, i), Version: "1.0.0", Kind: "library"}
		}
		var wg sync.WaitGroup
		for j := range 4 {
			a, _, err := svc.Create(ctx, agents.KindHost, fmt.Sprintf("r%d-%d", round, j), nil)
			if err != nil {
				t.Fatal(err)
			}
			mine := slices.Clone(pkgs)
			if j%2 == 1 {
				slices.Reverse(mine)
			}
			r := hostReport(uuid(round*10+j), time.Now(), mine...)
			r.Host.InstanceID = fmt.Sprintf("i-%d", round)
			wg.Go(func() {
				if _, err := svc.Ingest(ctx, a.ID, r); err != nil {
					t.Errorf("round %d agent %d: %v", round, j, err)
				}
			})
		}
		wg.Wait()
		if n := count(t, pool, "SELECT count(*) FROM agents WHERE resource_id = $1", vm); n != 1 {
			t.Errorf("round %d: %d agents on one machine", round, n)
		}
	}
}

type fullMailbox struct{ *fakeMailbox }

func (f fullMailbox) MailboxObjects(ctx context.Context, a provider.Account, b string) ([]provider.MailboxObject, error) {
	objs, _ := f.fakeMailbox.MailboxObjects(ctx, a, b)
	return objs, provider.ErrMailboxFull
}

type anySource struct{ mb provider.Mailbox }

func (s anySource) Mailbox(context.Context, int64) (provider.Mailbox, provider.Account, string, error) {
	return s.mb, provider.Account{ExternalID: "111111111111"}, "cloudminati-agents-111111111111", nil
}

// TestMailboxJunk: objects that are no report are downloaded once, and too many of them do not stop
// the machines already known.
func TestMailboxJunk(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	acc := count(t, pool, "INSERT INTO cloud_accounts (provider, external_id, name, status) VALUES ('aws', '111111111111', 'a', 'pending') RETURNING id")
	svc := agents.New(pool, scanner.New(pool, nil, scanner.DefaultConfig(), slog.New(slog.DiscardHandler)))
	mb := &fakeMailbox{objects: map[string][2]string{}}
	for i := range 20 {
		mb.objects[fmt.Sprintf("cloudminati/agents/junk-%d/report.json.gz", i)] = [2]string{"j1", "junk"}
	}
	for pass, want := range []int{20, 0} {
		mb.reads = 0
		if _, err := svc.ReadMailbox(ctx, fakeSource{mb}, acc); err != nil || mb.reads != want {
			t.Fatalf("pass %d: %d downloads, want %d, %v", pass, mb.reads, want, err)
		}
	}
	mb.objects["cloudminati/agents/junk-0/report.json.gz"] = [2]string{"j2", gz(t, hostReport(uuid(1), time.Now()))}
	res, err := svc.ReadMailbox(ctx, anySource{fullMailbox{mb}}, acc)
	if err == nil || res.Read != 1 {
		t.Errorf("a full mailbox: %+v %v", res, err)
	}
	for i := range 20 {
		delete(mb.objects, fmt.Sprintf("cloudminati/agents/junk-%d/report.json.gz", i))
	}
	if _, err := svc.ReadMailbox(ctx, fakeSource{mb}, acc); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, "SELECT count(*) FROM mailbox_rejects"); n != 0 {
		t.Errorf("%d rejected objects remembered after they are gone", n)
	}
	for key, want := range map[string]bool{"cloudminati/agents/i-0/report.json.gz": true, "cloudminati/agents/a/b/report.json.gz": false,
		"cloudminati/agents//report.json.gz": false, "cloudminati/agents/" + strings.Repeat("x", 300) + "/report.json.gz": false, "other/i-0/report.json.gz": false} {
		if _, ok := provider.MailboxAgent(key); ok != want {
			t.Errorf("%.60s: %v", key, ok)
		}
	}
}

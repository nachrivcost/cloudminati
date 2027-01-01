package agents_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
	"github.com/nachrivcost/cloudminati/internal/agents"
	"github.com/nachrivcost/cloudminati/internal/dbtest"
	"github.com/nachrivcost/cloudminati/internal/queue"
	"github.com/nachrivcost/cloudminati/internal/scanner"
)

func imagesReport(id, images int) agents.Report {
	r := hostReport(uuid(id), time.Now().Add(time.Duration(id-1000)*time.Second))
	r.Containers = nil
	for i := range images {
		r.Containers = append(r.Containers, agentapi.Container{ID: fmt.Sprintf("%012x", i), Name: "c", State: "running",
			Image: fmt.Sprintf("mute.example.com/a/b@sha256:%032x%032x", id, i)})
	}
	return r
}

// TestMailboxSharesOneTurn: whoever writes in a bucket can pass for many agents, which share the
// scans that one agent may queue.
func TestMailboxSharesOneTurn(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	jobs, err := queue.NewClient(pool, nil, queue.DefaultConfig(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	scans := scanner.New(pool, jobs, scanner.DefaultConfig(), slog.New(slog.DiscardHandler))
	svc := agents.New(pool, scans)
	acc := count(t, pool, "INSERT INTO cloud_accounts (provider, external_id, name, status) VALUES ('aws', '111111111111', 'a', 'pending') RETURNING id")
	mb := &fakeMailbox{objects: map[string][2]string{}}
	for i := range 6 {
		mb.objects[fmt.Sprintf("cloudminati/agents/i-%d/report.json.gz", i)] = [2]string{"e", gz(t, imagesReport(i+1, 10))}
	}
	if res, err := svc.ReadMailbox(ctx, fakeSource{mb}, acc); err != nil || res.Read != 6 {
		t.Fatalf("%+v %v", res, err)
	}
	if n := count(t, pool, "SELECT count(*) FROM river_job WHERE kind = 'scan_image'"); n != 5 {
		t.Errorf("%d scans queued by the bucket, want 5", n)
	}
	if n, err := scans.QueueWaiting(ctx); err != nil || n != 0 {
		t.Errorf("queued %d more with the share full, %v", n, err)
	}
}

// revoker revokes the agent once its images are being recorded.
type revoker struct {
	agents.Requester
	revoke func()
}

func (r revoker) RequestFor(ctx context.Context, agentID int64, ref scanner.Ref, tag string, queue bool) (int64, bool, error) {
	r.revoke()
	return r.Requester.RequestFor(ctx, agentID, ref, tag, queue)
}

func TestRevokeDuringAReport(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	jobs, err := queue.NewClient(pool, nil, queue.DefaultConfig(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	scans := scanner.New(pool, jobs, scanner.DefaultConfig(), slog.New(slog.DiscardHandler))
	plain := agents.New(pool, scans)
	a, _, err := plain.Create(ctx, agents.KindHost, "web-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	done := false
	svc := agents.New(pool, revoker{scans, func() {
		if !done {
			done = true
			if _, err := plain.Revoke(ctx, a.ID); err != nil {
				t.Error(err)
			}
		}
	}})
	if _, err := svc.Ingest(ctx, a.ID, imagesReport(1, 10)); !errors.Is(err, agents.ErrUnauthorized) {
		t.Fatalf("err = %v", err)
	}
	if n := count(t, pool, "SELECT count(*) FROM images"); n != 0 {
		t.Errorf("%d images of a revoked agent", n)
	}
	// Those that another resource runs stay, but the revoked agent queues nothing more.
	if _, err := pool.Exec(ctx, "INSERT INTO images (digest, registry, repository, requested_by) VALUES ('sha256:aa', 'r.example.com', 'a', $1)", a.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := scans.QueueWaiting(ctx); err != nil || n != 0 {
		t.Errorf("queued %d scans of a revoked agent, %v", n, err)
	}
}

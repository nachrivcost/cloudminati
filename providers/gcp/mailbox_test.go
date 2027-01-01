package gcp

import (
	"context"
	"errors"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

func TestMailboxOwner(t *testing.T) {
	api := newCompute()
	api.body["/b/lab-logs/o"] = `{"items":[{"name":"cloudminati/agents/vm-1/report.json.gz","etag":"e1","size":"5"}]}`
	api.body["/b/squatted/o"] = api.body["/b/lab-logs/o"]
	p, a := setup(t, api)
	objs, err := p.MailboxObjects(context.Background(), a, "lab-logs")
	if err != nil || len(objs) != 1 {
		t.Fatalf("own bucket: %+v %v", objs, err)
	}
	if _, err := p.MailboxObjects(context.Background(), a, "squatted"); !errors.Is(err, provider.ErrNoMailbox) {
		t.Errorf("a bucket outside the project must read as no mailbox: %v", err)
	}
	if _, err := p.MailboxRead(context.Background(), a, "squatted", objs[0].Key, 10); !errors.Is(err, provider.ErrNoMailbox) {
		t.Errorf("read from a bucket outside the project: %v", err)
	}
}

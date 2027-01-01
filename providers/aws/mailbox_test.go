package aws

import (
	"context"
	"errors"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

func TestMailbox(t *testing.T) {
	p, _ := newFake(nil)
	a := provider.Account{ExternalID: "111111111111"}
	if b := p.DefaultMailbox(a); b != "cloudminati-agents-111111111111" {
		t.Fatalf("default = %q", b)
	}
	objs, err := p.MailboxObjects(context.Background(), a, "cloudminati-agents-111111111111")
	if err != nil || len(objs) != 1 || objs[0].Key != "cloudminati/agents/i-0abc/report.json.gz" || objs[0].ETag != "e1" {
		t.Fatalf("objects = %+v %v", objs, err)
	}
	if _, err := p.MailboxRead(context.Background(), a, "b", objs[0].Key, 3); err == nil {
		t.Error("read over the limit")
	}
	if b, err := p.MailboxRead(context.Background(), a, "b", objs[0].Key, 10); err != nil || string(b) != "hello" {
		t.Fatalf("read = %q %v", b, err)
	}
	other := provider.Account{ExternalID: "222222222222"}
	if _, err := p.MailboxObjects(context.Background(), other, p.DefaultMailbox(other)); !errors.Is(err, provider.ErrNoMailbox) {
		t.Errorf("a bucket of another account must read as no mailbox: %v", err)
	}
}

package certificates

import (
	"context"
	"errors"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/certs"
	"github.com/nachrivcost/cloudminati/internal/dbtest"
)

func TestPolicy(t *testing.T) {
	ctx := context.Background()
	s := New(dbtest.Pool(t))
	p, err := s.Policy(ctx)
	if err != nil || p.MinRSABits != 2048 || p.ExpiringDays != 30 {
		t.Fatalf("default policy %+v: %v", p, err)
	}
	if err := s.SetPolicy(ctx, certs.Policy{MinRSABits: 3072, ExpiringDays: 45, WeakHashes: []string{"SHA1"}}); err != nil {
		t.Fatal(err)
	}
	if p, _ = s.Policy(ctx); p.MinRSABits != 3072 || p.ExpiringDays != 45 || len(p.WeakHashes) != 1 {
		t.Fatalf("stored policy %+v", p)
	}
	if err := s.SetPolicy(ctx, certs.Policy{ExpiringDays: 0}); !errors.Is(err, certs.ErrInvalidPolicy) {
		t.Fatalf("invalid policy: %v", err)
	}
}

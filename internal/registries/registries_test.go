package registries

import (
	"context"
	"errors"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/connections"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/dbtest"
	"github.com/nachrivcost/cloudminati/internal/secrets"
	"github.com/nachrivcost/cloudminati/providers/aws"
	"github.com/nachrivcost/cloudminati/providers/gcp"
)

func TestResolve(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	keys, err := secrets.ParseKeys(secrets.GenerateKey(), "")
	if err != nil {
		t.Fatal(err)
	}
	vault, err := secrets.Open(ctx, pool, keys)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := provider.NewRegistry(aws.New(aws.Config{}), gcp.New(gcp.Config{}))
	if err != nil {
		t.Fatal(err)
	}
	s := New(pool, reg, connections.New(pool, vault), vault)
	if _, err := pool.Exec(ctx, "INSERT INTO cloud_accounts (provider, external_id, name, status) VALUES ('aws', '333333333333', 'pending', 'pending')"); err != nil {
		t.Fatal(err)
	}

	c, err := s.Create(ctx, "https://Index.Docker.io/", "cmbot", "s3cret", nil)
	if err != nil || c.Host != "docker.io" {
		t.Fatalf("create: %+v %v", c, err)
	}
	if _, err := s.Create(ctx, "docker.io", "other", "x", nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("duplicate host: %v", err)
	}
	if _, err := s.Create(ctx, "harbor.acme.com/path", "u", "p", nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("host with a path: %v", err)
	}
	for _, c := range []struct {
		host, repo string
		want       Auth
		notLinked  bool
	}{
		{"index.docker.io", "library/nginx", Auth{Username: "cmbot", Password: "s3cret", Source: "credentials"}, false},
		{"ghcr.io", "acme/app", Auth{Source: "anonymous"}, false},
		{"222222222222.dkr.ecr.eu-west-1.amazonaws.com", "api", Auth{}, true}, // unknown account
		{"333333333333.dkr.ecr.eu-west-1.amazonaws.com", "api", Auth{}, true}, // pending account
		{"europe-west1-docker.pkg.dev", "other-project/repo/app", Auth{}, true},
		{"gcr.io", "other-project/app", Auth{}, true},
	} {
		got, err := s.Resolve(ctx, c.host, c.repo)
		if c.notLinked != errors.Is(err, ErrNotLinked) || !c.notLinked && (err != nil || got != c.want) {
			t.Errorf("%s/%s: %+v %v", c.host, c.repo, got, err)
		}
	}
	list, err := s.List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %+v %v", list, err)
	}
	if err := s.Delete(ctx, list[0].ID); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = pool.QueryRow(ctx, "SELECT count(*) FROM credentials").Scan(&n)
	if n != 0 {
		t.Errorf("%d secrets left after deleting the credential", n)
	}
	if err := s.Delete(ctx, list[0].ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete twice: %v", err)
	}
}

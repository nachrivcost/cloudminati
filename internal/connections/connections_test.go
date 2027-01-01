package connections

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/dbtest"
	"github.com/nachrivcost/cloudminati/internal/hierarchy"
	"github.com/nachrivcost/cloudminati/internal/secrets"
)

func TestAccountForProvider(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	keys, _ := secrets.ParseKeys(secrets.GenerateKey(), "")
	vault, err := secrets.Open(ctx, pool, keys)
	if err != nil {
		t.Fatal(err)
	}
	s := New(pool, vault)
	h := hierarchy.New(pool, []string{"aws"})
	c, _ := h.CreateClient(ctx, "ACME")
	p, _ := h.CreateProject(ctx, c.ID, "web")
	a, _ := h.CreateAccount(ctx, hierarchy.NewAccount{Provider: "aws", ExternalID: "111122223333", ProjectID: &p.ID})

	if _, err := s.Account(ctx, a); err != ErrNoConnection {
		t.Fatalf("no connection: %v", err)
	}
	cred, _ := json.Marshal(AccessKey{AccessKeyID: "AKIA", SecretAccessKey: "s"})
	if _, err := s.Create(ctx, NewConnection{Provider: "aws", Name: "hub", CredentialMode: ModeAccessKey, Credential: cred}); err != nil {
		t.Fatal(err)
	}
	acc, err := s.Account(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	ext, _ := s.AWSExternalID(ctx)
	if acc.Params[ParamRoleARN] != "arn:aws:iam::111122223333:role/CloudminatiReadOnly" ||
		acc.Params[ParamExternalID] != ext || acc.Params[ParamCredentialMode] != ModeAccessKey {
		t.Errorf("params = %v", acc.Params)
	}
	var got AccessKey
	if err := json.Unmarshal(acc.Credential, &got); err != nil || got.AccessKeyID != "AKIA" {
		t.Errorf("credential = %s", acc.Credential)
	}
	if again, _ := s.AWSExternalID(ctx); again != ext || len(ext) < 2 {
		t.Errorf("external id changed: %s %s", ext, again)
	}

	hub, _ := s.List(ctx)
	if err := s.Delete(ctx, hub[0].ID); !errors.Is(err, ErrConflict) {
		t.Errorf("delete the only connection, in use by default: %v", err)
	}

	// A second connection does not leave the account without the one it was using.
	other, err := s.Create(ctx, NewConnection{Provider: "aws", Name: "ambient", CredentialMode: ModeAmbient})
	if err != nil {
		t.Fatal(err)
	}
	if a, err = h.GetAccount(ctx, a.ID); err != nil || a.ConnectionID == nil || *a.ConnectionID != hub[0].ID {
		t.Fatalf("account after a second connection: %+v %v", a, err)
	}
	if err := s.Delete(ctx, hub[0].ID); !errors.Is(err, ErrConflict) {
		t.Errorf("delete a connection in use: %v", err)
	}
	if err := s.Delete(ctx, other.ID); err != nil {
		t.Errorf("delete an unused connection: %v", err)
	}

	// With two connections a new account must name one.
	if _, err := s.Create(ctx, NewConnection{Provider: "aws", Name: "ambient", CredentialMode: ModeAmbient}); err != nil {
		t.Fatal(err)
	}
	b, _ := h.CreateAccount(ctx, hierarchy.NewAccount{Provider: "aws", ExternalID: "444455556666", ProjectID: &p.ID})
	if _, err := s.Account(ctx, b); err != ErrNoConnection {
		t.Errorf("ambiguous connection: %v", err)
	}
}

func TestCheckRoleARN(t *testing.T) {
	for role, ok := range map[string]bool{
		"arn:aws:iam::111111111111:role/CloudminatiReadOnly":         true,
		"arn:aws-cn:iam::111111111111:role/path/CloudminatiReadOnly": true,
		"arn:aws:iam::222222222222:role/CloudminatiReadOnly":         false,
		"arn:aws:iam::111111111111:user/x":                           false,
		"CloudminatiReadOnly":                                        false,
	} {
		if err := CheckRoleARN("111111111111", role); (err == nil) != ok {
			t.Errorf("%s: %v", role, err)
		}
	}
}

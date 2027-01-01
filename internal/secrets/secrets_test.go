package secrets

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/dbtest"
)

func mustKeys(t *testing.T, active string, retired ...string) StaticKeys {
	t.Helper()
	ks, err := ParseKeys(active, strings.Join(retired, "\n"))
	if err != nil {
		t.Fatal(err)
	}
	return ks
}

func mustOpen(t *testing.T, pool *pgxpool.Pool, ks StaticKeys) *Vault {
	t.Helper()
	v, err := Open(context.Background(), pool, ks)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestRoundTripAndRotation(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	k1, k2 := GenerateKey(), GenerateKey()

	v1 := mustOpen(t, pool, mustKeys(t, k1))
	id, err := v1.Create(ctx, pool, "aws_access_key", []byte("AKIA-secret"), nil)
	if err != nil {
		t.Fatal(err)
	}
	var stored []byte
	_ = pool.QueryRow(ctx, "SELECT ciphertext FROM credentials WHERE id = $1", id).Scan(&stored)
	if strings.Contains(string(stored), "AKIA-secret") {
		t.Fatal("plaintext stored")
	}

	// New active key with the old one retired: still readable, then rotation moves everything.
	v2 := mustOpen(t, pool, mustKeys(t, k2, k1))
	if got, err := v2.Decrypt(ctx, id); err != nil || string(got) != "AKIA-secret" {
		t.Fatalf("decrypt with retired key: %q %v", got, err)
	}
	n, err := v2.Rotate(ctx)
	if err != nil || n != 1 {
		t.Fatalf("rotate: %d %v", n, err)
	}
	v3 := mustOpen(t, pool, mustKeys(t, k2))
	if got, err := v3.Decrypt(ctx, id); err != nil || string(got) != "AKIA-secret" {
		t.Fatalf("decrypt after rotation without the old key: %q %v", got, err)
	}
	if n, _ := v3.Rotate(ctx); n != 0 {
		t.Errorf("second rotation rewrapped %d", n)
	}
}

func TestStartupBlocked(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)

	// Without secrets the instance starts without a KEK, but cannot write secrets.
	empty := mustOpen(t, pool, StaticKeys{})
	if _, err := empty.Create(ctx, pool, "x", []byte("y"), nil); err != ErrNoKEK {
		t.Fatalf("create without KEK: %v", err)
	}

	v := mustOpen(t, pool, mustKeys(t, GenerateKey()))
	if _, err := v.Create(ctx, pool, "x", []byte("y"), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(ctx, pool, StaticKeys{}); err == nil || !strings.Contains(err.Error(), "CLOUDMINATI_KEK") {
		t.Errorf("open without KEK: %v", err)
	}
	if _, err := Open(ctx, pool, mustKeys(t, GenerateKey())); err == nil || !strings.Contains(err.Error(), "not loaded") {
		t.Errorf("open with another KEK: %v", err)
	}
}

func TestSwappedCiphertextsRejected(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	v := mustOpen(t, pool, mustKeys(t, GenerateKey()))
	a, _ := v.Create(ctx, pool, "kind", []byte("secret A"), nil)
	b, _ := v.Create(ctx, pool, "kind", []byte("secret B"), nil)

	// Copy row A's ciphertext and wrapped key into row B: B must not decrypt to A's secret.
	if _, err := pool.Exec(ctx, `UPDATE credentials SET (ciphertext, wrapped_dek) =
		(SELECT ciphertext, wrapped_dek FROM credentials WHERE id = $1) WHERE id = $2`, a, b); err != nil {
		t.Fatal(err)
	}
	if got, err := v.Decrypt(ctx, b); err == nil {
		t.Fatalf("swapped row decrypted to %q", got)
	}

	// Changing the kind also breaks the AAD.
	c, _ := v.Create(ctx, pool, "kind", []byte("secret C"), nil)
	_, _ = pool.Exec(ctx, "UPDATE credentials SET kind = 'other' WHERE id = $1", c)
	if _, err := v.Decrypt(ctx, c); err == nil {
		t.Fatal("row with a changed kind decrypted")
	}
}

func TestReplace(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	v := mustOpen(t, pool, mustKeys(t, GenerateKey()))
	id, _ := v.Create(ctx, pool, "kind", []byte("old"), nil)
	if err := v.Replace(ctx, pool, id, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if got, _ := v.Decrypt(ctx, id); string(got) != "new" {
		t.Errorf("after replace: %q", got)
	}
}

func TestParseKey(t *testing.T) {
	if _, err := ParseKey("c2hvcnQ="); err == nil {
		t.Error("short key accepted")
	}
	k1, _ := ParseKey(GenerateKey())
	k2, _ := ParseKey(GenerateKey())
	if k1.ID == k2.ID || len(k1.ID) != 32 {
		t.Errorf("fingerprints %s %s", k1.ID, k2.ID)
	}
}

package agents_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
	"github.com/nachrivcost/cloudminati/internal/agents"
	"github.com/nachrivcost/cloudminati/internal/dbtest"
	"github.com/nachrivcost/cloudminati/internal/scanner"
	"github.com/nachrivcost/cloudminati/internal/store"
)

var certNow = time.Now().Truncate(time.Second)

func hostCert(path, fp string) agentapi.Certificate {
	return agentapi.Certificate{
		Source: agentapi.CertHostFile, Path: path, SHA256: fp, Subject: "CN=shop.example.com", Issuer: "CN=R11,O=Let's Encrypt",
		Serial: "0a1b", SANs: []string{"shop.example.com"}, NotBefore: certNow.Add(-24 * time.Hour), NotAfter: certNow.Add(20 * 24 * time.Hour),
		KeyAlgorithm: "ecdsa", KeyBits: 256, KeyCurve: "P-256", SignatureAlgorithm: "ECDSA-SHA384",
	}
}

func TestCertificateReports(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	svc := agents.New(pool, scanner.New(pool, nil, scanner.DefaultConfig(), slog.New(slog.DiscardHandler)))
	count := func(sql string, args ...any) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	fp := strings.Repeat("ab", 32)
	other := strings.Repeat("cd", 32)

	// v1 reports keep working, and cannot carry certificates.
	old := hostReport("21111111-1111-4111-8111-111111111111", time.Now().Add(-time.Hour))
	old.Schema = 1
	if err := agents.Validate(&old, agents.KindHost, time.Now()); err != nil {
		t.Fatalf("schema 1: %v", err)
	}
	old.Certificates = []agentapi.Certificate{hostCert("/etc/nginx/ssl/shop.crt", fp)}
	if err := agents.Validate(&old, agents.KindHost, time.Now()); !errors.Is(err, agents.ErrInvalid) {
		t.Fatalf("certificates in schema 1: %v", err)
	}

	bad := []agentapi.Certificate{
		{Source: agentapi.CertK8sSecret, Namespace: "a", Name: "b", SHA256: fp},
		{Source: agentapi.CertHostFile, Path: "/x.pem"},
		func() agentapi.Certificate { c := hostCert("/x.pem", "ABC"); return c }(),
		func() agentapi.Certificate { c := hostCert("/x.pem", fp); c.KeyAlgorithm = "dsa"; return c }(),
		func() agentapi.Certificate {
			c := hostCert("/x.pem", fp)
			c.NotAfter = time.Date(9999, 12, 31, 23, 59, 59, 0, time.FixedZone("", -3600)) // year 10000 in UTC
			return c
		}(),
	}
	for i, c := range bad {
		r := hostReport("31111111-1111-4111-8111-111111111111", time.Now())
		r.Certificates = []agentapi.Certificate{c}
		if err := agents.Validate(&r, agents.KindHost, time.Now()); !errors.Is(err, agents.ErrInvalid) {
			t.Errorf("bad certificate %d accepted: %v", i, err)
		}
	}

	zoned := hostReport("31111111-1111-4111-8111-111111111111", time.Now())
	zoned.Host.IPs = []string{"fe80::1%eth0"}
	if err := agents.Validate(&zoned, agents.KindHost, time.Now()); !errors.Is(err, agents.ErrInvalid) {
		t.Errorf("address with a zone, which PostgreSQL refuses: %v", err)
	}

	a1, _, _ := svc.Create(ctx, agents.KindHost, "web-1", nil)
	a2, _, _ := svc.Create(ctx, agents.KindHost, "web-2", nil)
	r1 := hostReport("41111111-1111-4111-8111-111111111111", time.Now().Add(-time.Minute))
	r1.Certificates = []agentapi.Certificate{hostCert("/etc/nginx/ssl/shop.crt", fp), hostCert("/etc/haproxy/old.pem", other)}
	r2 := hostReport("51111111-1111-4111-8111-111111111111", time.Now().Add(-time.Minute))
	r2.Certificates = []agentapi.Certificate{hostCert("/etc/letsencrypt/live/shop/cert.pem", fp)}
	for _, x := range []struct {
		id  int64
		rep agents.Report
	}{{a1.ID, r1}, {a2.ID, r2}} {
		if err := agents.Validate(&x.rep, agents.KindHost, time.Now()); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Ingest(ctx, x.id, x.rep); err != nil {
			t.Fatal(err)
		}
	}
	// The same certificate on two machines is one fingerprint with two locations, even unlinked.
	if n := count("SELECT count(*) FROM certificate_locations WHERE certificate_id = (SELECT id FROM certificates WHERE sha256 = $1)", fp); n != 2 {
		t.Fatalf("locations of the shared certificate = %d, want 2", n)
	}
	// A new snapshot replaces the previous one.
	r3 := hostReport("61111111-1111-4111-8111-111111111111", time.Now())
	r3.Certificates = []agentapi.Certificate{hostCert("/etc/nginx/ssl/shop.crt", fp)}
	if _, err := svc.Ingest(ctx, a1.ID, r3); err != nil {
		t.Fatal(err)
	}
	if n := count("SELECT count(*) FROM certificate_locations WHERE agent_id = $1", a1.ID); n != 1 {
		t.Fatalf("locations of web-1 after a new report = %d, want 1", n)
	}
	if _, err := svc.Revoke(ctx, a2.ID); err != nil {
		t.Fatal(err)
	}
	if n := count("SELECT count(*) FROM certificate_locations WHERE agent_id = $1", a2.ID); n != 0 {
		t.Fatalf("a revoked agent keeps %d locations", n)
	}
}

// TestCertificateOwnership: an agent that declares false data for a fingerprint, before or after
// anyone else, never changes what the others see of that certificate.
func TestCertificateOwnership(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	svc := agents.New(pool, scanner.New(pool, nil, scanner.DefaultConfig(), slog.New(slog.DiscardHandler)))
	fp := strings.Repeat("ab", 32)
	n := 0
	report := func(a agents.Agent, c agentapi.Certificate) {
		t.Helper()
		n++
		r := hostReport(fmt.Sprintf("%08d-1111-4111-8111-111111111111", n), time.Now().Add(time.Duration(n-60)*time.Second))
		r.Certificates = []agentapi.Certificate{c}
		if _, err := svc.Ingest(ctx, a.ID, r); err != nil {
			t.Fatal(err)
		}
	}
	seen := func(a agents.Agent) string {
		t.Helper()
		var s string
		if err := pool.QueryRow(ctx, `SELECT c.subject FROM certificate_locations l JOIN certificates c ON c.id = l.certificate_id
			WHERE l.agent_id = $1`, a.ID).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	evil, _, _ := svc.Create(ctx, agents.KindHost, "evil", nil)
	good, _, _ := svc.Create(ctx, agents.KindHost, "good", nil)
	honest := hostCert("/etc/nginx/ssl/shop.crt", fp)
	fake := honest
	fake.Subject, fake.NotAfter = "CN=fake", honest.NotAfter.AddDate(5, 0, 0)

	report(evil, fake)
	report(good, honest)
	if got := seen(good); got != honest.Subject {
		t.Errorf("the honest agent shows %q", got)
	}
	// The instance parses the certificate of a provider: every location shows that from now on.
	if _, err := store.New(pool).UpsertCertificate(ctx, store.UpsertCertificateParams{Sha256: fp, Subject: honest.Subject, Issuer: honest.Issuer,
		Serial: honest.Serial, Sans: honest.SANs, NotBefore: honest.NotBefore, NotAfter: honest.NotAfter, KeyAlgorithm: honest.KeyAlgorithm,
		SignatureAlgorithm: honest.SignatureAlgorithm, Now: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if got := seen(evil); got != honest.Subject {
		t.Errorf("after the provider read it, the row still says %q", got)
	}
	report(evil, fake)
	report(good, honest)
	for _, a := range []agents.Agent{evil, good} {
		if got := seen(a); got != honest.Subject {
			t.Errorf("%s shows %q, want the data the instance parsed", a.Name, got)
		}
	}
	if _, err := svc.Revoke(ctx, good.ID); err != nil {
		t.Fatal(err)
	}
	var own int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM certificates WHERE agent_id = $1", good.ID).Scan(&own); err != nil || own != 0 {
		t.Errorf("rows of a revoked agent = %d %v", own, err)
	}
}

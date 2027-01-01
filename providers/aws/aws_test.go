package aws

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/certs"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/core/provider/conformance"
)

func TestConformance(t *testing.T) {
	p, _ := newFake(nil)
	a := testAWSAccount()
	conformance.Run(t, p, conformance.Options{Account: &a, ReconstructionSamples: reconstructionSamples(t)})
}

func collectAll(t *testing.T, p *Provider) map[string]provider.Resource {
	t.Helper()
	ctx := context.Background()
	scopes, err := p.ListScopes(ctx, testAWSAccount())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]provider.Resource{}
	for _, s := range scopes {
		if err := p.Collect(ctx, testAWSAccount(), s, func(r provider.Resource) error {
			out[r.NativeID] = r
			return nil
		}); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	return out
}

func TestScopes(t *testing.T) {
	p, _ := newFake(nil)
	scopes, err := p.ListScopes(context.Background(), testAWSAccount())
	if err != nil {
		t.Fatal(err)
	}
	// 11 regional collectors × 2 enabled regions + 2 global.
	if len(scopes) != 24 {
		t.Errorf("got %d scopes", len(scopes))
	}
	if !slices.Contains(scopes, provider.Scope{Region: provider.Global, Collector: "s3.buckets"}) {
		t.Error("missing the global S3 scope")
	}
}

func TestNormalization(t *testing.T) {
	p, getFunction := newFake(nil)
	rs := collectAll(t, p)

	in := rs["i-0abc"]
	if in.Name != "web-1" || in.State != "running" || in.Region != "eu-west-1" {
		t.Errorf("instance = %+v", in)
	}
	wantIPs := []provider.IP{
		{Addr: netip.MustParseAddr("10.0.1.10"), Kind: provider.IPPrivate},
		{Addr: netip.MustParseAddr("203.0.113.10"), Kind: provider.IPPublic},
		{Addr: netip.MustParseAddr("10.0.1.11"), Kind: provider.IPPrivate},
		{Addr: netip.MustParseAddr("2001:db8::10"), Kind: provider.IPPublic},
	}
	if !slices.Equal(in.IPs, wantIPs) {
		t.Errorf("instance IPs = %v", in.IPs)
	}
	if !slices.Contains(in.FQDNs, "ec2-203-0-113-10.eu-west-1.compute.amazonaws.com") {
		t.Errorf("FQDNs are not lowercased: %v", in.FQDNs)
	}
	if _, ok := rs["i-0dead"]; ok {
		t.Error("terminated instance collected")
	}
	if in.ARNOrSelfLink != "arn:aws:ec2:eu-west-1:111122223333:instance/i-0abc" {
		t.Errorf("ARN = %s", in.ARNOrSelfLink)
	}

	if db := rs["db-ABCDEF"]; db.Name != "orders" || db.Version.Product != "postgresql" || db.Version.Precision != 2 ||
		!slices.Equal(db.FQDNs, []string{"orders.abc.eu-west-1.rds.amazonaws.com"}) {
		t.Errorf("rds instance = %+v %+v", db, db.Version)
	}
	if cl := rs["cluster-XYZ"]; cl.Version.Product != "mysql" || len(cl.FQDNs) != 2 {
		t.Errorf("aurora cluster = %+v", cl)
	}
	if lb := rs["app/web/7f3a"]; len(lb.IPs) != 3 {
		t.Errorf("alb ips from its interfaces = %+v", lb.IPs)
	}
	if lb := rs["net/edge/50dc6c495c0c9188"]; lb.Tags["env"] != "prod" || len(lb.IPs) != 2 {
		t.Errorf("nlb = %+v", lb)
	}
	if k := rs["arn:aws:eks:eu-west-1:111122223333:cluster/prod"]; k.Version.Raw != "1.33" ||
		!slices.Equal(k.FQDNs, []string{"abc123.gr7.eu-west-1.eks.amazonaws.com"}) {
		t.Errorf("eks = %+v", k)
	}
	if cf := rs["E123"]; !slices.Equal(cf.FQDNs, []string{"d111.cloudfront.net", "www.example.com"}) || cf.Region != provider.Global {
		t.Errorf("cloudfront = %+v", cf)
	}

	if b := rs["legacy"]; b.Attributes["bucket_region"] != "eu-west-1" || b.Tags == nil || len(b.Tags) != 0 {
		t.Errorf("bucket without BucketRegion nor tags = %+v", b)
	}
	if b := rs["locked"]; b.Tags != nil || b.Attributes[provider.AttrTagsUnavailable] != "AccessDenied" {
		t.Errorf("bucket with denied tags = %+v", b)
	}

	img := rs["arn:aws:lambda:eu-west-1:111122223333:function:image-fn"]
	if img.Attributes["image_uri"] != "111122223333.dkr.ecr.eu-west-1.amazonaws.com/app@sha256:abc" {
		t.Errorf("image function = %+v", img.Attributes)
	}
	for _, v := range img.Attributes {
		if s, ok := v.(string); ok && s == "https://presigned.example/never-used" {
			t.Error("the presigned package URL was stored")
		}
	}
	if *getFunction != 1 {
		t.Errorf("GetFunction called %d times; only image functions need it", *getFunction)
	}
	if zip := rs["arn:aws:lambda:eu-west-1:111122223333:function:zip-fn"]; zip.Version == nil || zip.Version.Raw != "python3.12" {
		t.Errorf("zip function = %+v", zip)
	}
}

func TestCertificatesListEveryKeyAndN2(t *testing.T) {
	p, _ := newFake(nil)
	acmGetCalls.Store(0)
	acmCache.Lock()
	acmCache.m = map[string][]byte{}
	acmCache.Unlock()
	rs := collectAll(t, p)
	for _, arn := range []string{certRSA, certEC, certN2, certNoBody, certCF} {
		if _, ok := rs[arn]; !ok {
			t.Errorf("certificate %s not listed", arn)
		}
	}
	rsa := rs[certRSA]
	if len(rsa.Certificate) == 0 || rsa.State != "ISSUED" || rsa.Tags["env"] != "prod" || rsa.Attributes["type"] != "IMPORTED" ||
		!slices.Equal(rsa.Attributes["in_use_by"].([]string), []string{albARN}) {
		t.Errorf("imported certificate = %+v", rsa)
	}
	if c, err := certs.Parse(rs[certEC].Certificate); err != nil || c.KeyCurve != "P-384" {
		t.Errorf("ECDSA certificate: %+v, %v", c, err)
	}
	if pending := rs[certNoBody]; len(pending.Certificate) != 0 || pending.State != "PENDING_VALIDATION" {
		t.Errorf("pending certificate = %+v", pending)
	}
	// The pending one has no serial, so only the four issued certificates are fetched, once.
	if n := acmGetCalls.Load(); n != 4 {
		t.Errorf("GetCertificate calls = %d, want 4", n)
	}
	collectAll(t, p)
	if n := acmGetCalls.Load(); n != 4 {
		t.Errorf("GetCertificate calls after a second sync = %d, want 4 (cached)", n)
	}
}

func TestValidateAccessReportsEachService(t *testing.T) {
	p, _ := newFake(map[string]bool{"eks": true, "cloudtrail": true})
	r, err := p.ValidateAccess(context.Background(), testAWSAccount())
	if err != nil {
		t.Fatal(err)
	}
	if r.OK() {
		t.Fatal("report OK with denied services")
	}
	failed := map[string]bool{}
	for _, s := range r.Services {
		if !s.OK {
			failed[s.Service] = true
		}
	}
	if len(failed) != 2 || !failed["eks"] || !failed["cloudtrail"] {
		t.Errorf("failed services = %v", failed)
	}

	p, _ = newFake(map[string]bool{"sts": true})
	r, _ = p.ValidateAccess(context.Background(), testAWSAccount())
	if len(r.Services) != 1 || r.Services[0].OK {
		t.Errorf("without the role: %+v", r)
	}

	other := testAWSAccount()
	other.ExternalID = "999999999999"
	p, _ = newFake(nil)
	r, _ = p.ValidateAccess(context.Background(), other)
	if r.OK() {
		t.Error("a role of another account passed")
	}
}

func TestThrottlingIsMarked(t *testing.T) {
	if err := wrap("op", apiErr("ThrottlingException")); !errors.Is(err, provider.ErrThrottled) {
		t.Errorf("throttling not marked: %v", err)
	}
	if err := wrap("op", apiErr("AccessDenied")); errors.Is(err, provider.ErrThrottled) {
		t.Errorf("access denied marked as throttling: %v", err)
	}
}

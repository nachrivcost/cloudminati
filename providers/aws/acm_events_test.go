package aws

import (
	"testing"
	"time"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// TestCertificateEvents uses the CloudTrail records of real calls: CloudTrail hides the
// private key and leaves the tags of ImportCertificate out of requestParameters.
func TestCertificateEvents(t *testing.T) {
	const prefix = "arn:aws:acm:eu-west-1:111122223333:certificate/"
	for _, c := range []struct{ file, name, arn, domain string }{
		{"ImportCertificate", "ImportCertificate", prefix + "76c9c6ad-6594-3ff3-db9e-caa448bb7ee2", ""},
		{"ImportCertificate-reimport", "ImportCertificate", prefix + "ecec1396-7c8c-89ce-175e-2d3a7bb63935", ""},
		{"DeleteCertificate", "DeleteCertificate", prefix + "b9d8b2f6-b29f-9dae-ea3c-68d822189af4", ""},
		{"RequestCertificate", "RequestCertificate", prefix + "651d1f4e-4db4-224f-b866-653b623c223d", "pending.cm-t702.example.com"},
	} {
		raw := fixture(t, c.file)
		e, ok := normalizeEvent("111122223333", "eu-west-1", "id-"+c.file, c.name, time.Now(), raw, nil)
		if !ok || len(e.ResourceRefs) != 1 || e.ResourceRefs[0] != c.arn {
			t.Fatalf("%s refs = %v (%v)", c.file, e.ResourceRefs, ok)
		}
		if e.Author.ID != "example-user" {
			t.Errorf("%s author = %+v", c.file, e.Author)
		}
		rs, err := extractCertificate(provider.AuditEvent{EventName: c.name, Region: "eu-west-1", Raw: []byte(raw)})
		if err != nil || len(rs) != 1 || rs[0].NativeID != c.arn || rs[0].ProviderType != typeCertificate || rs[0].Name != c.domain {
			t.Fatalf("%s extract = %+v, %v", c.file, rs, err)
		}
		if c.name == "ImportCertificate" && rs[0].Attributes["type"] != "IMPORTED" {
			t.Fatalf("%s = %+v", c.file, rs[0])
		}
		if c.name == "RequestCertificate" && rs[0].Tags["purpose"] != "cloudminati-tests" {
			t.Fatalf("request tags = %v", rs[0].Tags)
		}
	}
	if refs := trailRefs(trailRecord{RequestParameters: []byte(`{"certificateArn":"` + certRSA + `"}`)}); len(refs) != 1 || refs[0] != certRSA {
		t.Fatalf("trail refs = %v", refs)
	}
}

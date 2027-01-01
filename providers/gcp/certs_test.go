package gcp

import (
	"net/http"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/certs"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

func TestCollectCertificates(t *testing.T) {
	p, a := setup(t, newCompute())
	rs := collect(t, p, a)
	mail, ilb, web := rs["gcp.compute.ssl_certificate/mail-cert"], rs["gcp.compute.region_ssl_certificate/ilb-cert"], rs["gcp.compute.ssl_certificate/web-cert"]
	if mail.ProviderType != typeSSLCert || mail.Region != provider.Global || len(mail.Certificate) == 0 {
		t.Errorf("global self-managed certificate = %+v", mail)
	}
	if in, err := certs.Parse(mail.Certificate); err != nil || in.KeyBits != 1024 {
		t.Errorf("parsed %+v, %v", in, err)
	}
	if ilb.ProviderType != typeRegionSSLCert || ilb.Region != "europe-west1" {
		t.Errorf("regional certificate = %+v", ilb)
	}
	if web.State != "provisioning" || len(web.Certificate) != 0 {
		t.Errorf("provisioning managed certificate = %+v", web)
	}
	shop := rs["gcp.certificatemanager.certificate/shop"]
	if shop.ProviderType != typeCertManagerCert || shop.Region != provider.Global || shop.State != "active" || len(shop.Certificate) == 0 ||
		shop.Tags["env"] != "prod" || len(shop.Attributes["used_by"].([]string)) != 1 {
		t.Errorf("certificate manager = %+v", shop)
	}
	if in := rs["gcp.certificatemanager.regional_certificate/internal"]; in.ProviderType != typeCertManagerRegionCert ||
		in.Region != "europe-west1" || in.Attributes["type"] != "SELF_MANAGED" {
		t.Errorf("regional certificate manager = %+v", in)
	}
}

// Without the wildcard location, the locations are listed one by one.
func TestCertManagerWithoutWildcard(t *testing.T) {
	api := newCompute()
	api.status["/v1/projects/lab-project/locations/-/certificates"] = http.StatusBadRequest
	api.body["/v1/projects/lab-project/locations/-/certificates"] = `{"error":{"code":400,"message":"bad location"}}`
	api.body["/v1/projects/lab-project/locations"] = `{"locations":[{"name":"projects/lab-project/locations/global"}]}`
	api.body["/v1/projects/lab-project/locations/global/certificates"] = `{"certificates":[{"name":"projects/lab-project/locations/global/certificates/only","selfManaged":{}}]}`
	p, a := setup(t, api)
	rs := collect(t, p, a)
	if _, ok := rs["gcp.certificatemanager.certificate/only"]; !ok {
		t.Error("certificate of the listed location missing")
	}
}

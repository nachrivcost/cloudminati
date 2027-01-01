package api

import (
	"testing"

	"github.com/nachrivcost/cloudminati/internal/certs"
)

func TestCertificateAPI(t *testing.T) {
	ta := newTestAPI(t)
	admin := ta.login(t, "admin@example.com")
	user := ta.login(t, "user@example.com")
	var list struct {
		Entries []any `json:"entries"`
		Total   int64 `json:"total"`
	}
	if code := user.do("GET", "/api/certificates?status=weak", nil, &list); code != 200 || list.Total != 0 {
		t.Fatalf("list: %d %+v", code, list)
	}
	if code := user.do("GET", "/api/certificates?status=bogus", nil, nil); code != 400 {
		t.Errorf("bad status: %d", code)
	}
	if code := user.do("GET", "/api/certificates/loc-1", nil, nil); code != 404 {
		t.Errorf("unknown certificate: %d", code)
	}
	if code := user.do("PUT", "/api/certificate-policy", certs.DefaultPolicy, nil); code != 403 {
		t.Errorf("user changes the policy: %d", code)
	}
	if code := admin.do("PUT", "/api/certificate-policy", map[string]any{"min_rsa_bits": 2048, "weak_hashes": []string{"CRC32"}, "expiring_days": 30}, nil); code != 400 {
		t.Errorf("invalid policy: %d", code)
	}
	var got certPolicyJSON
	want := certs.Policy{MinRSABits: 3072, WeakHashes: []string{"SHA1"}, ExpiringDays: 45}
	if code := admin.do("PUT", "/api/certificate-policy", want, &got); code != 200 || got.Policy.MinRSABits != 3072 || got.Policy.ExpiringDays != 45 {
		t.Errorf("put: %d %+v", code, got)
	}
	var ov overviewJSON
	if code := user.do("GET", "/api/overview", nil, &ov); code != 200 || ov.Certificates == nil {
		t.Errorf("overview without certificate figures: %d %+v", code, ov.Certificates)
	}
}

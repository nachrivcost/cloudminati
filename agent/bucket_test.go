package agent_test

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/nachrivcost/cloudminati/agent"
	"github.com/nachrivcost/cloudminati/internal/agentapi"
)

func TestMailboxKey(t *testing.T) {
	for _, c := range []struct {
		host agentapi.Host
		want string
	}{
		{agentapi.Host{Hostname: "web-1", InstanceID: "i-0abc"}, "cloudminati/agents/i-0abc/report.json.gz"},
		{agentapi.Host{Hostname: "db 1/../x"}, "cloudminati/agents/db-1-..-x/report.json.gz"},
		{agentapi.Host{Hostname: "api", InstanceID: "4120938493021"}, "cloudminati/agents/4120938493021/report.json.gz"},
	} {
		if got := agent.MailboxKey(agentapi.Report{Host: &c.host}); got != c.want {
			t.Errorf("%+v: %q, want %q", c.host, got, c.want)
		}
	}
	for name, want := range map[string]string{"prod": "cloudminati/agents/cluster-prod/report.json.gz", "": "cloudminati/agents/cluster-6f1c-uid/report.json.gz"} {
		if got := agent.MailboxKey(agentapi.Report{Cluster: &agentapi.Cluster{UID: "6f1c-uid", Name: name}}); got != want {
			t.Errorf("cluster %q: %q, want %q", name, got, want)
		}
	}
}

func TestLoadBucket(t *testing.T) {
	c, err := agent.Load(env(map[string]string{"CLOUDMINATI_BUCKET": "s3://cloudminati-agents-111111111111"}), false)
	if err != nil || c.Bucket == nil || c.Bucket.Host != "cloudminati-agents-111111111111" || c.Token != "" {
		t.Fatalf("bucket config: %+v %v", c, err)
	}
	for _, bad := range []string{"https://x", "s3://", "gs://b/sub/dir", "ftp://b"} {
		if _, err := agent.Load(env(map[string]string{"CLOUDMINATI_BUCKET": bad}), false); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

// TestSendToGCS writes a report to a fake Cloud Storage with a token from a fake metadata server.
func TestSendToGCS(t *testing.T) {
	var key string
	var got agentapi.Report
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/instance/service-accounts/default/token"):
			if r.Header.Get("Metadata-Flavor") != "Google" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"tok","expires_in":3600}`))
		case r.URL.Path == "/upload/b/cloudminati-agents-proj-1/o":
			if r.Header.Get("Authorization") != "Bearer tok" || r.URL.Query().Get("uploadType") != "media" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			key = r.URL.Query().Get("name")
			zr, _ := gzip.NewReader(r.Body)
			b, _ := io.ReadAll(zr)
			_ = json.Unmarshal(b, &got)
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	agent.SetGCEMetadata(srv.URL + "/")
	agent.SetGCSUpload(srv.URL + "/upload")
	b, _ := url.Parse("gs://cloudminati-agents-proj-1")
	a, err := agent.New(agent.Config{Kind: "host", Bucket: b, Interval: time.Hour}, pkgs, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	r, _ := a.Build(context.Background())
	r.Host.InstanceID = "4120938493021"
	if _, err := a.Send(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if key != "cloudminati/agents/4120938493021/report.json.gz" || got.ReportID != r.ReportID || len(got.Packages) != 1 {
		t.Fatalf("uploaded %q %+v", key, got)
	}
}

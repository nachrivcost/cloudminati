package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
)

// mailboxPrefix must match provider.MailboxPrefix; the agent does not import the instance's packages.
const mailboxPrefix = "cloudminati/agents/"

// accountBucket is the mailbox of the onboarding template, which names its account: anyone could
// have taken the name in another one.
var accountBucket = regexp.MustCompile(`^cloudminati-agents-(\d{12})$`)

var unsafeKey = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// mailboxKey names the agent's object: its cloud instance id, else its hostname, or its cluster's
// name, else the cluster uid.
func mailboxKey(r agentapi.Report) string {
	name := "unknown"
	if c := r.Cluster; c != nil {
		name = "cluster-" + c.UID
		if c.Name != "" {
			name = "cluster-" + c.Name
		}
	} else if r.Host != nil {
		name = r.Host.Hostname
		if r.Host.InstanceID != "" {
			name = r.Host.InstanceID
		}
	}
	name = strings.Trim(unsafeKey.ReplaceAllString(name, "-"), "-.")
	if len(name) > 128 {
		name = name[:128]
	}
	return mailboxPrefix + name + "/report.json.gz"
}

// putReport writes the compressed report to the bucket with the identity of the machine:
// the instance profile on EC2 (IMDSv2) or the service account of a Compute Engine VM.
func (a *Agent) putReport(ctx context.Context, r agentapi.Report, body []byte) error {
	key := mailboxKey(r)
	switch a.cfg.Bucket.Scheme {
	case "s3":
		return a.putS3(ctx, key, body)
	case "gs":
		return a.putGCS(ctx, key, body)
	}
	return fmt.Errorf("unknown bucket scheme %q", a.cfg.Bucket.Scheme)
}

func (a *Agent) putS3(ctx context.Context, key string, body []byte) error {
	opts := []func(*awsconfig.LoadOptions) error{awsconfig.WithEC2IMDSRegion()}
	if a.cfg.BucketRegion != "" {
		opts = append(opts, awsconfig.WithRegion(a.cfg.BucketRegion))
	}
	cfg, err := awsconfig.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return fmt.Errorf("aws credentials: %w", err)
	}
	in := &s3.PutObjectInput{
		Bucket: aws.String(a.cfg.Bucket.Host), Key: aws.String(key), Body: bytes.NewReader(body),
		ContentType: aws.String("application/gzip"),
	}
	if m := accountBucket.FindStringSubmatch(a.cfg.Bucket.Host); m != nil {
		in.ExpectedBucketOwner = aws.String(m[1])
	}
	_, err = s3.NewFromConfig(cfg).PutObject(ctx, in)
	if err != nil {
		return fmt.Errorf("put s3://%s/%s: %w", a.cfg.Bucket.Host, key, err)
	}
	return nil
}

// putGCS uploads with the JSON API and a token of the VM's service account from the metadata server.
func (a *Agent) putGCS(ctx context.Context, key string, body []byte) error {
	tok, err := gceToken(ctx)
	if err != nil {
		return err
	}
	u := gcsUpload + "/b/" + url.PathEscape(a.cfg.Bucket.Host) + "/o?uploadType=media&name=" + url.QueryEscape(key)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/gzip")
	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("upload gs://%s/%s: status %d: %s", a.cfg.Bucket.Host, key, resp.StatusCode, bytes.TrimSpace(msg))
	}
	return nil
}

// gcsUpload is Cloud Storage's JSON API upload endpoint.
var gcsUpload = "https://storage.googleapis.com/upload/storage/v1"

func gceToken(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, gceMetadata+"instance/service-accounts/default/token", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Metadata-Flavor", "Google")
	resp, err := metadataClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("service account token: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var t struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&t); err != nil || t.AccessToken == "" {
		return "", fmt.Errorf("service account token: status %d", resp.StatusCode)
	}
	return t.AccessToken, nil
}

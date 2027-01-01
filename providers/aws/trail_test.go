package aws

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/nachrivcost/cloudminati/internal/connections"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

const (
	trailOwner  = "222233334444"
	trailBucket = "org-trail-logs"
	trailBase   = "o-abcdefghij/AWSLogs/o-abcdefghij"
)

type trailObject struct {
	body     []byte
	modified time.Time
}

// fakeTrailBucket serves the log files of an organization trail.
type fakeTrailBucket struct {
	fakeAWS
	objects map[string]trailObject
	mu      *sync.Mutex
	got     *[]string
}

func (f fakeTrailBucket) owner(o *string) error {
	if aws.ToString(o) != trailOwner {
		return apiErr("AccessDenied")
	}
	return nil
}

func (f fakeTrailBucket) GetBucketLocation(_ context.Context, in *s3.GetBucketLocationInput, _ ...func(*s3.Options)) (*s3.GetBucketLocationOutput, error) {
	return &s3.GetBucketLocationOutput{LocationConstraint: "eu-west-1"}, f.owner(in.ExpectedBucketOwner)
}

func (f fakeTrailBucket) ListObjectsV2(_ context.Context, in *s3.ListObjectsV2Input, _ ...func(*s3.Options)) (*s3.ListObjectsV2Output, error) {
	if err := f.owner(in.ExpectedBucketOwner); err != nil {
		return nil, err
	}
	prefix, out := aws.ToString(in.Prefix), &s3.ListObjectsV2Output{}
	keys := make([]string, 0, len(f.objects))
	for k := range f.objects {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	seen := map[string]bool{}
	for _, k := range keys {
		rest, ok := strings.CutPrefix(k, prefix)
		if !ok {
			continue
		}
		if in.Delimiter != nil {
			if dir, _, ok := strings.Cut(rest, "/"); ok {
				if p := prefix + dir + "/"; !seen[p] {
					seen[p] = true
					out.CommonPrefixes = append(out.CommonPrefixes, s3types.CommonPrefix{Prefix: aws.String(p)})
				}
				continue
			}
		}
		out.Contents = append(out.Contents, s3types.Object{Key: aws.String(k), LastModified: aws.Time(f.objects[k].modified)})
	}
	return out, nil
}

func (f fakeTrailBucket) GetObject(_ context.Context, in *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	if err := f.owner(in.ExpectedBucketOwner); err != nil {
		return nil, err
	}
	f.mu.Lock()
	*f.got = append(*f.got, aws.ToString(in.Key))
	f.mu.Unlock()
	o, ok := f.objects[aws.ToString(in.Key)]
	if !ok {
		return nil, apiErr("NoSuchKey")
	}
	return &s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(o.body))}, nil
}

// logFile gzips {"Records": [...]} with the given documents, as CloudTrail writes them.
func logFile(t *testing.T, docs ...string) []byte {
	t.Helper()
	var recs []json.RawMessage
	for _, d := range docs {
		recs = append(recs, json.RawMessage(d))
	}
	b, err := json.Marshal(map[string]any{"Records": recs})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write(b)
	_ = zw.Close()
	return buf.Bytes()
}

// record turns a fixture into a log record of another event id, region and flags.
func record(t *testing.T, doc, id, region string, edit func(map[string]any)) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(doc), &m); err != nil {
		t.Fatal(err)
	}
	m["eventID"], m["awsRegion"], m["readOnly"], m["eventCategory"] = id, region, false, "Management"
	if edit != nil {
		edit(m)
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func trailAcct() provider.Account {
	return provider.Account{ExternalID: testAccount, Params: map[string]string{
		connections.ParamRoleARN:    "arn:aws:iam::" + testAccount + ":role/CloudminatiReadOnly",
		connections.ParamExternalID: "ext",
		connections.ParamTrailURI:   "s3://" + trailBucket + "/" + trailBase + "/",
		connections.ParamTrailOwner: trailOwner,
	}}
}

func TestFetchAuditEventsFromTrail(t *testing.T) {
	now := time.Date(2026, 12, 14, 0, 10, 0, 0, time.UTC)
	run, stop := fixture(t, "RunInstances"), fixture(t, "TerminateInstances")
	dir := trailBase + "/" + testAccount + "/CloudTrail/"
	objects := map[string]trailObject{
		// Uploaded before the cursor minus the overlap: not read.
		dir + "eu-west-1/2026/12/13/old.json.gz": {logFile(t, record(t, run, "old", "eu-west-1", nil)), now.Add(-time.Hour)},
		// The previous day's folder still holds files uploaded inside the window.
		dir + "eu-west-1/2026/12/13/late.json.gz": {logFile(t,
			record(t, run, "run", "eu-west-1", nil),
			record(t, run, "read", "eu-west-1", func(m map[string]any) { m["readOnly"] = true }),
			record(t, run, "data", "eu-west-1", func(m map[string]any) { m["eventCategory"] = "Data" }),
			record(t, run, "kms", "eu-west-1", func(m map[string]any) { m["eventSource"] = "kms.amazonaws.com" }),
			record(t, run, "failed", "eu-west-1", func(m map[string]any) { m["errorCode"] = "Client.UnauthorizedOperation" }),
		), now.Add(-12 * time.Minute)},
		dir + "us-east-1/2026/12/14/a.json.gz":  {logFile(t, record(t, stop, "stop", "us-east-1", nil)), now.Add(-2 * time.Minute)},
		dir + "us-east-1/2026/12/14/digest.txt": {nil, now},
	}
	var got []string
	f := fakeTrailBucket{objects: objects, mu: &sync.Mutex{}, got: &got}
	var roles []string
	var rolesMu sync.Mutex
	p := New(Config{now: func() time.Time { return now }, clients: func(a provider.Account, _ string) *clients {
		rolesMu.Lock()
		roles = append(roles, a.ExternalID+" "+a.Params[connections.ParamRoleARN])
		rolesMu.Unlock()
		return &clients{s3For: func(string) s3API { return f }}
	}})

	var events []provider.AuditEvent
	cursors := []provider.AuditCursor{{AccountExternalID: testAccount, Source: trailSource("eu-west-1"), Time: now.Add(-20 * time.Minute)}}
	next, err := p.FetchAuditEvents(context.Background(), []provider.Account{trailAcct()}, cursors, func(e provider.AuditEvent) error {
		events = append(events, e)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, e := range events {
		ids = append(ids, e.EventID+"@"+e.Region)
	}
	slices.Sort(ids)
	if want := []string{"run@eu-west-1", "stop@us-east-1"}; !slices.Equal(ids, want) {
		t.Errorf("events = %v, want %v", ids, want)
	}
	for _, e := range events {
		if len(e.ResourceRefs) == 0 || e.Author.Type == "" || e.AccountExternalID != testAccount {
			t.Errorf("event %s: refs %v, author %+v", e.EventID, e.ResourceRefs, e.Author)
		}
	}
	if len(next) != 2 || next[0].Source != trailSource("eu-west-1") || next[1].Source != trailSource("us-east-1") || !next[0].Time.Equal(now) {
		t.Errorf("cursors = %+v", next)
	}
	if slices.Contains(got, dir+"eu-west-1/2026/12/13/old.json.gz") || slices.Contains(got, dir+"us-east-1/2026/12/14/digest.txt") {
		t.Errorf("read %v", got)
	}
	for _, r := range roles {
		if r != trailOwner+" arn:aws:iam::"+trailOwner+":role/CloudminatiReadOnly" {
			t.Errorf("the bucket must be read with the log archive role, got %q", r)
		}
	}
}

func TestTrailNeedsTheBucketOwner(t *testing.T) {
	now := time.Now()
	var got []string
	f := fakeTrailBucket{objects: map[string]trailObject{}, mu: &sync.Mutex{}, got: &got}
	p := New(Config{now: func() time.Time { return now }, clients: func(provider.Account, string) *clients {
		return &clients{s3For: func(string) s3API { return f }}
	}})
	a := trailAcct()
	a.Params[connections.ParamTrailOwner] = "999999999999"
	_, err := p.FetchAuditEvents(context.Background(), []provider.Account{a}, nil, func(provider.AuditEvent) error { return nil })
	if !errors.Is(err, provider.ErrNoAccess) {
		t.Errorf("a bucket of another owner must be refused: %v", err)
	}
}

// The refs of the log records cover the resources LookupEvents lists for the same events.
func TestTrailRefs(t *testing.T) {
	for name, want := range map[string][]string{
		"RunInstances":           {"i-0d644b8c6b39aa932"},
		"TerminateInstances":     {"i-0d644b8c6b39aa932"},
		"CreateVpc":              {"vpc-066d1ad794fc5a954"},
		"DeleteSubnet":           {"subnet-0f8f6a5598c5d5e11"},
		"CreateDBInstance":       {"demo-lab-t5-cmk"},
		"CreateFunction20150331": {"scheduler_stop"},
		"CreateBucket":           {"pre-app-platform-demo-agent"},
		"CreateCluster":          {"pre-app-platform"},
	} {
		var r trailRecord
		if err := json.Unmarshal([]byte(fixture(t, name)), &r); err != nil {
			t.Fatal(err)
		}
		refs := trailRefs(r)
		for _, noise := range []string{"pending", "running", "cpu", "eu-west-1a"} {
			if slices.Contains(refs, noise) {
				t.Errorf("%s: %q is a state, resource kind or zone, not a resource: %v", name, noise, refs)
			}
		}
		for _, w := range want {
			if !slices.Contains(refs, w) {
				t.Errorf("%s: refs %v miss %s", name, refs, w)
			}
		}
	}
}

func TestTrailRecordsStreams(t *testing.T) {
	var n int
	body := logFile(t, `{"eventID":"a"}`, `{"eventID":"b"}`)
	if err := trailRecords(bytes.NewReader(body), func(json.RawMessage) error { n++; return nil }); err != nil || n != 2 {
		t.Errorf("n = %d, err = %v", n, err)
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write([]byte(`["not an object"]`))
	_ = zw.Close()
	if err := trailRecords(&buf, func(json.RawMessage) error { return nil }); err == nil {
		t.Error("a file that is not {\"Records\": [...]} must fail")
	}
}

// TestTrailRecordLimit: a record that expands to gigabytes is refused before it is in memory.
func TestTrailRecordLimit(t *testing.T) {
	big := `{"eventID":"` + strings.Repeat("a", maxTrailValue+1<<20) + `"}`
	err := trailRecords(bytes.NewReader(logFile(t, `{"eventID":"a"}`, big)), func(json.RawMessage) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "a record over") {
		t.Errorf("err = %v", err)
	}
	many := make([]string, 40)
	for i := range many {
		many[i] = `{"eventID":"` + strings.Repeat("a", 1<<20) + `"}`
	}
	n := 0
	if err := trailRecords(bytes.NewReader(logFile(t, many...)), func(json.RawMessage) error { n++; return nil }); err != nil || n != len(many) {
		t.Errorf("n = %d, err = %v", n, err)
	}
}

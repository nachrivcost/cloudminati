package aws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"
	cttypes "github.com/aws/aws-sdk-go-v2/service/cloudtrail/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"golang.org/x/time/rate"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// fixtures are the anonymized CloudTrail events.
const fixtures = "testdata/audit"

var auditNow = time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)

// fakeTrail serves LookupEvents from a fixed history per region, newest first.
type fakeTrail struct {
	fakeAWS
	regions []string
	events  map[string][]cttypes.Event
	denied  map[string]bool
	// cut fails the requests of a region after that many.
	cut   int
	mu    *sync.Mutex
	calls map[string][]cloudtrail.LookupEventsInput
}

func (f fakeTrail) DescribeRegions(context.Context, *ec2.DescribeRegionsInput, ...func(*ec2.Options)) (*ec2.DescribeRegionsOutput, error) {
	var out ec2.DescribeRegionsOutput
	for _, r := range f.regions {
		out.Regions = append(out.Regions, ec2types.Region{RegionName: aws.String(r)})
	}
	return &out, nil
}

func (f fakeTrail) LookupEvents(_ context.Context, in *cloudtrail.LookupEventsInput, _ ...func(*cloudtrail.Options)) (*cloudtrail.LookupEventsOutput, error) {
	f.mu.Lock()
	f.calls[f.region] = append(f.calls[f.region], *in)
	n := len(f.calls[f.region])
	f.mu.Unlock()
	if f.cut > 0 && n > f.cut {
		return nil, context.DeadlineExceeded
	}
	if f.denied[f.region] {
		return nil, apiErr("AccessDeniedException")
	}
	var match []cttypes.Event
	for _, e := range f.events[f.region] {
		if !e.EventTime.Before(*in.StartTime) && !e.EventTime.After(*in.EndTime) {
			match = append(match, e)
		}
	}
	off, _ := strconv.Atoi(aws.ToString(in.NextToken))
	end := min(off+int(aws.ToInt32(in.MaxResults)), len(match))
	out := &cloudtrail.LookupEventsOutput{Events: match[off:end]}
	if end < len(match) {
		out.NextToken = aws.String(strconv.Itoa(end))
	}
	return out, nil
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(fixtures, name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// trailEvent builds a LookupEvents entry around a CloudTrail document.
func trailEvent(t *testing.T, id string, at time.Time, doc string, refs ...string) cttypes.Event {
	t.Helper()
	var head struct {
		EventName   string `json:"eventName"`
		EventSource string `json:"eventSource"`
	}
	if err := json.Unmarshal([]byte(doc), &head); err != nil {
		t.Fatal(err)
	}
	e := cttypes.Event{
		EventId: aws.String(id), EventName: aws.String(head.EventName), EventSource: aws.String(head.EventSource),
		EventTime: aws.Time(at), CloudTrailEvent: aws.String(doc), ReadOnly: aws.String("false"),
	}
	for _, r := range refs {
		e.Resources = append(e.Resources, cttypes.Resource{ResourceName: aws.String(r)})
	}
	return e
}

func newTrailProvider(f fakeTrail, now *time.Time) *Provider {
	return New(Config{now: func() time.Time { return *now }, clients: func(_ provider.Account, region string) *clients {
		g := f
		g.region = region
		return &clients{ec2: g, cloudtrail: g}
	}})
}

func TestFetchAuditEvents(t *testing.T) {
	run := fixture(t, "RunInstances")
	// 120 instance events in eu-west-1 (3 pages), plus noise that must be skipped.
	var eu []cttypes.Event
	for i := range 120 {
		eu = append(eu, trailEvent(t, fmt.Sprintf("ev-%03d", i), auditNow.Add(-time.Duration(i)*time.Second), run, "i-0abc", "i-0abc"))
	}
	ssm := `{"eventName":"UpdateInstanceInformation","eventSource":"ssm.amazonaws.com","userIdentity":{"type":"AssumedRole"}}`
	failed := `{"eventName":"TerminateInstances","eventSource":"ec2.amazonaws.com","errorCode":"Client.UnauthorizedOperation","userIdentity":{"type":"AssumedRole"}}`
	eu = append(eu, trailEvent(t, "noise", auditNow.Add(-3*time.Minute), ssm), trailEvent(t, "failed", auditNow.Add(-4*time.Minute), failed))
	// Older than the overlap: not read on the first fetch.
	eu = append(eu, trailEvent(t, "old", auditNow.Add(-20*time.Minute), run))
	global := trailEvent(t, "bucket", auditNow.Add(-time.Minute), fixture(t, "CreateBucket"), "example-bucket")

	f := fakeTrail{
		regions: []string{"ap-south-1", "eu-west-1"},
		events:  map[string][]cttypes.Event{"eu-west-1": eu, homeRegion: {global}},
		mu:      &sync.Mutex{}, calls: map[string][]cloudtrail.LookupEventsInput{},
	}
	now := auditNow
	p := newTrailProvider(f, &now)
	account := testAWSAccount()

	var got []provider.AuditEvent
	start := time.Now()
	cursors, err := p.FetchAuditEvents(t.Context(), []provider.Account{account}, nil, func(e provider.AuditEvent) error {
		got = append(got, e)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// 3 pages at 1.5 requests/s take at least 1.33 s.
	if d := time.Since(start); d < 1300*time.Millisecond {
		t.Errorf("3 pages took %s; the limiter should space them", d)
	}
	if len(got) != 121 {
		t.Fatalf("got %d events, want 120 instance events and the bucket", len(got))
	}
	ids := map[string]bool{}
	for _, e := range got {
		ids[e.EventID] = true
	}
	for _, skipped := range []string{"noise", "failed", "old"} {
		if ids[skipped] {
			t.Errorf("event %q should not be emitted", skipped)
		}
	}
	e := got[slices.IndexFunc(got, func(e provider.AuditEvent) bool { return e.EventID == "ev-000" })]
	if e.EventName != "RunInstances" || e.AccountExternalID != testAccount || !e.OccurredAt.Equal(auditNow) ||
		!slices.Equal(e.ResourceRefs, []string{"i-0abc"}) || len(e.Raw) == 0 {
		t.Errorf("event = %+v", e)
	}

	want := []provider.AuditCursor{
		{AccountExternalID: testAccount, Source: "cloudtrail:ap-south-1", Time: auditNow},
		{AccountExternalID: testAccount, Source: "cloudtrail:eu-west-1", Time: auditNow},
		{AccountExternalID: testAccount, Source: "cloudtrail:us-east-1", Time: auditNow},
	}
	if !slices.Equal(cursors, want) {
		t.Errorf("cursors = %+v", cursors)
	}
	in := f.calls["eu-west-1"][0]
	if len(in.LookupAttributes) != 1 || in.LookupAttributes[0].AttributeKey != cttypes.LookupAttributeKeyReadOnly ||
		aws.ToString(in.LookupAttributes[0].AttributeValue) != "false" || !in.StartTime.Equal(auditNow.Add(-provider.AuditOverlap)) {
		t.Errorf("first request = %+v", in)
	}
	if len(f.calls["eu-west-1"]) != 3 {
		t.Errorf("eu-west-1 requests = %d, want 3", len(f.calls["eu-west-1"]))
	}

	// The next read starts 15 min before the cursor, and a new region starts at the oldest cursor.
	now = auditNow.Add(30 * time.Minute)
	f.regions = append(f.regions, "eu-south-2")
	p = newTrailProvider(f, &now)
	clear(f.calls)
	again := 0
	if _, err := p.FetchAuditEvents(t.Context(), []provider.Account{account}, cursors[:2], func(provider.AuditEvent) error {
		again++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{"eu-west-1", "eu-south-2", homeRegion} {
		if s := f.calls[r][0].StartTime; !s.Equal(auditNow.Add(-provider.AuditOverlap)) {
			t.Errorf("%s starts at %s", r, s)
		}
	}
	if again != 121 {
		t.Errorf("second read emitted %d; the overlap repeats the 15 min before the cursor", again)
	}
}

func TestFetchAuditEventsPartial(t *testing.T) {
	f := fakeTrail{
		regions: []string{"eu-west-1"}, denied: map[string]bool{"eu-west-1": true},
		mu: &sync.Mutex{}, calls: map[string][]cloudtrail.LookupEventsInput{},
	}
	now := auditNow
	p := newTrailProvider(f, &now)
	cursors, err := p.FetchAuditEvents(t.Context(), []provider.Account{testAWSAccount()}, nil, func(provider.AuditEvent) error { return nil })
	if !errors.Is(err, provider.ErrNoAccess) {
		t.Fatalf("err = %v, want ErrNoAccess", err)
	}
	if len(cursors) != 1 || cursors[0].Source != "cloudtrail:us-east-1" {
		t.Errorf("cursors = %+v, want only the region that was read", cursors)
	}

	// An emit failure stops the read and is returned as is.
	f.denied = nil
	f.events = map[string][]cttypes.Event{"eu-west-1": {trailEvent(t, "a", auditNow, fixture(t, "CreateVpc"))}}
	p = newTrailProvider(f, &now)
	boom := errors.New("database down")
	if _, err := p.FetchAuditEvents(t.Context(), []provider.Account{testAWSAccount()}, nil, func(provider.AuditEvent) error { return boom }); !errors.Is(err, boom) {
		t.Errorf("err = %v", err)
	}
}

// A burst of calls, denied ones too, must not hide what happened before it.
func TestFetchAuditEventsBurst(t *testing.T) {
	denied := `{"eventName":"RunInstances","eventSource":"ec2.amazonaws.com","errorCode":"Client.UnauthorizedOperation"}`
	var events []cttypes.Event
	for i := range 6000 {
		events = append(events, trailEvent(t, fmt.Sprintf("noise-%d", i), auditNow.Add(-time.Duration(i)*100*time.Millisecond), denied))
	}
	events = append(events, trailEvent(t, "victim", auditNow.Add(-12*time.Minute), fixture(t, "CreateVpc")))
	for _, c := range []struct {
		name string
		cut  int
	}{{"whole read", 0}, {"read out of time", 200}} {
		t.Run(c.name, func(t *testing.T) {
			f := fakeTrail{regions: []string{homeRegion}, events: map[string][]cttypes.Event{homeRegion: events}, cut: c.cut,
				mu: &sync.Mutex{}, calls: map[string][]cloudtrail.LookupEventsInput{}}
			now := auditNow
			p := newTrailProvider(f, &now)
			p.limiters.Store(testAccount+"/"+homeRegion, rate.NewLimiter(rate.Inf, 1))
			known := []provider.AuditCursor{{AccountExternalID: testAccount, Source: "cloudtrail:us-east-1", Time: auditNow.Add(-14 * time.Minute)}}
			seen := 0
			next, err := p.FetchAuditEvents(t.Context(), []provider.Account{testAWSAccount()}, known, func(e provider.AuditEvent) error {
				if e.EventID == "victim" {
					seen++
				}
				return nil
			})
			if seen == 0 || len(next) != 1 || next[0].Time.Before(auditNow.Add(-12*time.Minute)) {
				t.Fatalf("victim seen %d times, cursors = %+v, err = %v", seen, next, err)
			}
			if c.cut == 0 && (err != nil || !next[0].Time.Equal(auditNow)) {
				t.Errorf("cursor = %s, err = %v", next[0].Time, err)
			}
			if c.cut > 0 && (err == nil || !next[0].Time.Before(auditNow)) {
				t.Errorf("a read out of time moved the cursor to %s (%v)", next[0].Time, err)
			}
		})
	}
}

func TestAuthor(t *testing.T) {
	cases := []struct {
		name string
		doc  string
		want provider.Author
	}{
		{"terraform role", fixture(t, "CreateBucket"), provider.Author{
			Type: provider.AuthorMachine, ID: "TerraformCrossAccountRole", Role: "TerraformCrossAccountRole",
			Session: "aws-go-sdk-1141937634397786837", RawType: "AssumedRole",
		}},
		{"karpenter through ec2fleet", fixture(t, "RunInstances"), provider.Author{
			Type: provider.AuthorProviderService, ID: "ec2fleet.amazonaws.com", Role: "KarpenterController-24383418478378517633156616",
			Session: "1582388636446578653", RawType: "AssumedRole",
		}},
		{"role named like identity center", `{"userIdentity":{"type":"AssumedRole","arn":"arn:aws:sts::111122223333:assumed-role/AWSReservedSSO_Admin_0123/boss@example.com","sessionContext":{"sessionIssuer":{"userName":"AWSReservedSSO_Admin_0123","arn":"arn:aws:iam::111122223333:role/AWSReservedSSO_Admin_0123"}}}}`,
			provider.Author{Type: provider.AuthorMachine, ID: "AWSReservedSSO_Admin_0123", Role: "AWSReservedSSO_Admin_0123", Session: "boss@example.com", RawType: "AssumedRole"}},
		{"identity center", `{"userIdentity":{"type":"AssumedRole","arn":"arn:aws:sts::111122223333:assumed-role/AWSReservedSSO_Admin_0123/user@example.com","sessionContext":{"sessionIssuer":{"userName":"AWSReservedSSO_Admin_0123","arn":"arn:aws:iam::111122223333:role/aws-reserved/sso.amazonaws.com/eu-west-1/AWSReservedSSO_Admin_0123"}}}}`,
			provider.Author{Type: provider.AuthorPerson, ID: "user@example.com", Role: "AWSReservedSSO_Admin_0123", Session: "user@example.com", RawType: "AssumedRole"}},
		{"source identity", `{"userIdentity":{"type":"AssumedRole","arn":"arn:aws:sts::111122223333:assumed-role/Deploy/s1","sessionContext":{"sessionIssuer":{"userName":"Deploy"},"sourceIdentity":"alice"}}}`,
			provider.Author{Type: provider.AuthorMachine, ID: "Deploy", Role: "Deploy", Session: "alice", RawType: "AssumedRole"}},
		{"iam user", `{"userIdentity":{"type":"IAMUser","userName":"Alice"}}`, provider.Author{Type: provider.AuthorPerson, ID: "Alice", RawType: "IAMUser"}},
		{"root with alias", `{"userIdentity":{"type":"Root","userName":"lab"}}`, provider.Author{Type: provider.AuthorPerson, ID: "root (lab)", RawType: "Root"}},
		{"identity center user", `{"userIdentity":{"type":"IdentityCenterUser","onBehalfOf":{"userId":"544894e8"}}}`, provider.Author{Type: provider.AuthorPerson, ID: "544894e8", RawType: "IdentityCenterUser"}},
		{"federated user", `{"userIdentity":{"type":"FederatedUser","arn":"arn:aws:sts::111122223333:federated-user/bob","sessionContext":{"sessionIssuer":{"type":"IAMUser","userName":"ci-bot"}}}}`, provider.Author{Type: provider.AuthorPerson, ID: "ci-bot", Session: "bob", RawType: "FederatedUser"}},
		{"federated by root", `{"userIdentity":{"type":"FederatedUser","arn":"arn:aws:sts::111122223333:federated-user/bob","sessionContext":{"sessionIssuer":{"type":"Root"}}}}`, provider.Author{Type: provider.AuthorPerson, ID: "root", Session: "bob", RawType: "FederatedUser"}},
		{"aws service", `{"userIdentity":{"type":"AWSService","invokedBy":"autoscaling.amazonaws.com"}}`, provider.Author{Type: provider.AuthorProviderService, ID: "autoscaling.amazonaws.com", RawType: "AWSService"}},
		{"other account", `{"userIdentity":{"type":"AWSAccount","accountId":"444455556666"}}`, provider.Author{Type: provider.AuthorMachine, ID: "444455556666", RawType: "AWSAccount"}},
		{"unknown", `{"userIdentity":{"type":"Unknown"}}`, provider.Author{Type: provider.AuthorUnknown, RawType: "Unknown", UnknownReason: provider.UnknownProviderUnknown}},
	}
	for _, c := range cases {
		var ct cloudTrailEvent
		if err := json.Unmarshal([]byte(c.doc), &ct); err != nil {
			t.Fatal(err)
		}
		if got := author(ct.UserIdentity); got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestAuditEventRefsOfListenersAndKeys(t *testing.T) {
	for raw, want := range map[string]string{
		`{"requestParameters":{"listenerArn":"arn:aws:elasticloadbalancing:eu-west-1:111122223333:listener/app/web/7f3a/abc"}}`:   "arn:aws:elasticloadbalancing:eu-west-1:111122223333:loadbalancer/app/web/7f3a",
		`{"requestParameters":{"loadBalancerArn":"arn:aws:elasticloadbalancing:eu-west-1:111122223333:loadbalancer/net/edge/1"}}`: "arn:aws:elasticloadbalancing:eu-west-1:111122223333:loadbalancer/net/edge/1",
		`{"requestParameters":{"keyId":"1234abcd-12ab-34cd-56ef-1234567890ab"}}`:                                                  "arn:aws:kms:eu-west-1:111122223333:key/1234abcd-12ab-34cd-56ef-1234567890ab",
		`{"responseElements":{"keyMetadata":{"arn":"arn:aws:kms:eu-west-1:111122223333:key/k1"}}}`:                                "arn:aws:kms:eu-west-1:111122223333:key/k1",
	} {
		ev, ok := normalizeEvent("111122223333", "eu-west-1", "1", "X", time.Now(), raw, nil)
		if !ok || !slices.Contains(ev.ResourceRefs, want) {
			t.Errorf("%s: refs = %v, want %s", raw, ev.ResourceRefs, want)
		}
	}
	ev, _ := normalizeEvent("111122223333", "eu-west-1", "1", "X", time.Now(), `{"requestParameters":{"keyId":"alias/aws/s3"}}`, nil)
	if len(ev.ResourceRefs) != 0 {
		t.Errorf("an alias became a ref: %v", ev.ResourceRefs)
	}
}

// The caller chooses the request: a field of another type must not stop the read.
func TestAuditEventWithUnexpectedTypes(t *testing.T) {
	ev, ok := normalizeEvent("111122223333", "eu-west-1", "1", "X", time.Now(), `{"requestParameters":{"id":["x"]},"userIdentity":{"type":"IAMUser","userName":"eve"}}`, nil)
	if !ok || ev.Author.ID != "eve" {
		t.Errorf("event = %+v, %v", ev, ok)
	}
	if _, ok := normalizeEvent("111122223333", "eu-west-1", "1", "X", time.Now(), `{"errorCode":"Denied","requestParameters":{"id":["x"]}}`, nil); ok {
		t.Error("a denied call was kept")
	}
}

func TestAuditEventRefsFromRequest(t *testing.T) {
	raw := `{"eventName":"UpdateDistribution","requestParameters":{"id":"E2GNM4EHK3YLYY"},"userIdentity":{"type":"IAMUser"}}`
	ev, ok := auditEvent("111122223333", "us-east-1", cttypes.Event{EventId: aws.String("1"), EventName: aws.String("UpdateDistribution"), CloudTrailEvent: aws.String(raw)})
	if !ok || len(ev.ResourceRefs) != 1 || ev.ResourceRefs[0] != "E2GNM4EHK3YLYY" {
		t.Errorf("refs = %v (%v)", ev.ResourceRefs, ok)
	}
}

// A public IP that is not an Elastic IP changes when the instance stops and starts.
func TestStartAndStopExplainNetworkChanges(t *testing.T) {
	for _, name := range []string{"StartInstances", "StopInstances"} {
		if !slices.Contains(eventMap[typeInstance][name], provider.ChangeNetwork) {
			t.Errorf("%s does not explain a network change", name)
		}
	}
}

package syncer

import (
	"slices"
	"testing"
)

func TestSummarizeMissingPermission(t *testing.T) {
	ok := func(c, r string) ScopeResult { return ScopeResult{Collector: c, Region: r, OK: true} }
	denied := func(c, r string) ScopeResult {
		return ScopeResult{Collector: c, Region: r, Error: "AccessDenied", noAccess: true}
	}
	failed := func(c, r string) ScopeResult { return ScopeResult{Collector: c, Region: r, Error: "timeout"} }

	res := summarize([]ScopeResult{ok("ec2", "a"), ok("ec2", "b"), denied("acm", "a"), denied("acm", "b")})
	if res.Status != StatusCompleted || res.Stats.Failed != 0 || !slices.Equal(res.Stats.MissingPermission, []string{"acm"}) || !res.Scopes[2].MissingPermission {
		t.Errorf("outdated role: %+v", res)
	}
	res = summarize([]ScopeResult{ok("ec2", "a"), ok("ec2", "b"), denied("acm", "a"), ok("acm", "b")})
	if res.Status != StatusPartial || res.Stats.Failed != 1 || res.Stats.MissingPermission != nil {
		t.Errorf("denied in one region only is a failure: %+v", res)
	}
	res = summarize([]ScopeResult{failed("ec2", "a"), denied("acm", "a"), ok("lambda", "a")})
	if res.Status != StatusPartial || res.Stats.Failed != 1 {
		t.Errorf("other failures still count: %+v", res)
	}
	res = summarize([]ScopeResult{failed("ec2", "a"), denied("acm", "a")})
	if res.Status != StatusNoAccess && res.Status != StatusError {
		t.Errorf("nothing worked: %+v", res)
	}
	if res.Stats.MissingPermission != nil {
		t.Errorf("without a working collector nothing is a missing permission: %+v", res)
	}
	res = summarize([]ScopeResult{denied("ec2", "a"), denied("acm", "a")})
	if res.Status != StatusNoAccess {
		t.Errorf("every scope denied: %+v", res)
	}
}

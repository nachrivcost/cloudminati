package main

import "testing"

func p(s string) *string { return &s }

func TestJudge(t *testing.T) {
	want := expect{Kind: "create", Author: author{Type: "machine", ID: "cm-e2e-machine", Session: "cloudminati-e2e"}}
	ok := event{Kind: "create", Attribution: "done", AuthorType: p("machine"), AuthorID: p("cm-e2e-machine"), AuthorRole: p("cm-e2e-machine"), AuthorSession: p("cloudminati-e2e")}
	wrong := event{Kind: "create", Attribution: "done", AuthorType: p("person"), AuthorID: p("ana")}
	unknown := event{Kind: "create", Attribution: "done", AuthorType: p("unknown"), UnknownReason: p("no_matching_event")}
	for name, c := range map[string]struct {
		events      []event
		ok, pending bool
	}{
		"matching":            {[]event{wrong, ok}, true, false},
		"wrong author":        {[]event{wrong}, false, false},
		"unknown with reason": {[]event{unknown}, false, false},
		"pending":             {[]event{{Kind: "create", Attribution: "pending"}}, false, true},
		"not detected yet":    {[]event{{Kind: "tags", Attribution: "done"}}, false, true},
	} {
		v := judge(want, c.events)
		if v.OK != c.ok || v.Pending != c.pending {
			t.Errorf("%s: %+v", name, v)
		}
	}
	if v := judge(want, []event{unknown}); v.Detail != "got done: unknown  (no_matching_event)" {
		t.Errorf("detail = %q", v.Detail)
	}
}

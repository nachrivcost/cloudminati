package main

import (
	"fmt"
	"strings"
)

// author is the attribution a change must get; empty fields are not checked.
type author struct {
	Type, ID, Role, Session string
}

func (a author) String() string {
	s := a.Type + " " + a.ID
	if a.Role != "" {
		s += " role=" + a.Role
	}
	if a.Session != "" {
		s += " session=" + a.Session
	}
	return s
}

// expect is one change provoked by a phase and the author Cloudminati must give it.
type expect struct {
	What     string // human label, e.g. "VPC created by the machine role"
	NativeID string
	Kind     string // change_kind
	Author   author
}

// event is the part of GET /api/resources/{id}/events the battery reads.
type event struct {
	Kind          string  `json:"change_kind"`
	Attribution   string  `json:"attribution"`
	AuthorType    *string `json:"author_type"`
	AuthorID      *string `json:"author_id"`
	AuthorRole    *string `json:"author_role"`
	AuthorSession *string `json:"author_session"`
	UnknownReason *string `json:"unknown_reason"`
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// verdict is the outcome of one expectation: pending means wait and sync again.
type verdict struct {
	OK, Pending bool
	Detail      string
}

// judge compares the events of a resource with an expectation. Any event of the kind with the
// right author passes, since a sync can split one change in several rows.
func judge(e expect, events []event) verdict {
	var got []string
	pending := false
	for _, ev := range events {
		if ev.Kind != e.Kind {
			continue
		}
		if ev.Attribution == "pending" {
			pending = true
			continue
		}
		a := author{Type: str(ev.AuthorType), ID: str(ev.AuthorID), Role: str(ev.AuthorRole), Session: str(ev.AuthorSession)}
		if matches(e.Author, a) {
			return verdict{OK: true, Detail: a.String()}
		}
		d := ev.Attribution + ": " + a.String()
		if r := str(ev.UnknownReason); r != "" {
			d += " (" + r + ")"
		}
		got = append(got, d)
	}
	if pending {
		return verdict{Pending: true, Detail: "attribution pending"}
	}
	if len(got) == 0 {
		return verdict{Pending: true, Detail: "no " + e.Kind + " change yet"}
	}
	return verdict{Detail: "got " + strings.Join(got, "; ")}
}

func matches(want, got author) bool {
	for _, f := range [][2]string{{want.Type, got.Type}, {want.ID, got.ID}, {want.Role, got.Role}, {want.Session, got.Session}} {
		if f[0] != "" && !strings.EqualFold(f[0], f[1]) {
			return false
		}
	}
	return true
}

type result struct {
	Lab, Phase string
	expect
	verdict
}

func (r result) String() string {
	mark := "OK  "
	if !r.OK {
		mark = "FAIL"
	}
	return fmt.Sprintf("%s %s/%s: %s (%s %s) want %s: %s", mark, r.Lab, r.Phase, r.What, r.Kind, r.NativeID, r.Author, r.Detail)
}

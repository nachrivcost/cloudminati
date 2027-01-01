package audit

import (
	"math/rand/v2"
	"testing"
	"time"
)

// TestHostileEventDoesNotStopTheAudit: whoever calls the cloud API chooses strings that PostgreSQL
// refuses; the event is stored and the cursor moves.
func TestHostileEventDoesNotStopTheAudit(t *testing.T) {
	e := setup(t)
	ev := event(1, e.now.Add(-time.Minute))
	ev.Raw = []byte(`{"userAgent":"x\u0000\ud800"}`)
	ev.Author.Session, ev.ResourceRefs = "s\x00", []string{"i-1\x00"}
	e.trail.events = append(e.trail.events, ev)
	if res := e.run(t); res.Status != StatusOK || res.New != 1 {
		t.Errorf("read = %+v", res)
	}
}

// An event the database refuses is left out; the rest of the read and the cursor go on.
func TestRefusedEventDoesNotStopTheAudit(t *testing.T) {
	e := setup(t)
	bad, long := event(1, e.now.Add(-2*time.Minute)), event(2, e.now.Add(-time.Minute))
	bad.OccurredAt = time.Date(300000, 1, 1, 0, 0, 0, 0, time.UTC)
	b := make([]byte, 6000)
	for i := range b {
		b[i] = byte('a' + rand.IntN(26))
	}
	long.ResourceRefs = append(long.ResourceRefs, string(b))
	e.trail.events = append(e.trail.events, bad, long, event(3, e.now))
	if res := e.run(t); res.Status != StatusOK || res.New != 2 {
		t.Errorf("read = %+v", res)
	}
}

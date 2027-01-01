package agents

import (
	"testing"
	"time"
)

// TestDailyVolume: an agent sends a full report every 6 h, not one every 10 minutes.
func TestDailyVolume(t *testing.T) {
	h := &handler{agents: map[int64]*sender{}}
	now := time.Now()
	for i := range 3 {
		if d := h.sender(1).bytes.ReserveN(now, MaxUncompressed).DelayFrom(now); d > 0 {
			t.Errorf("full report %d waits %s", i+1, d)
		}
	}
	if d := h.sender(1).bytes.ReserveN(now, MaxUncompressed).DelayFrom(now); d < 5*time.Hour || d > 7*time.Hour {
		t.Errorf("the fourth waits %s, want about 6 h", d)
	}
	if d := h.sender(2).bytes.ReserveN(now, MaxUncompressed).DelayFrom(now); d > 0 {
		t.Errorf("another agent waits %s", d)
	}
}

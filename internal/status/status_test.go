package status

import (
	"strconv"
	"testing"
	"time"
)

func TestStatusLogCapacityAndOrder(t *testing.T) {
	l := NewStatusLog()
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

	l.Add(base, "", "collect", "Network")
	if len(l.Recent()) != 0 {
		t.Fatal("expected empty platform to be ignored")
	}

	for i := 0; i < StatusLogCapacity+5; i++ {
		l.Add(base.Add(time.Duration(i)*time.Second), "CHZZK", "collect", "Err"+strconv.Itoa(i))
	}

	recent := l.Recent()
	if len(recent) != StatusLogCapacity {
		t.Fatalf("len = %d, want %d", len(recent), StatusLogCapacity)
	}
	if recent[0].ErrorKind != "Err34" || recent[len(recent)-1].ErrorKind != "Err5" {
		t.Fatalf("unexpected order: first=%s last=%s", recent[0].ErrorKind, recent[len(recent)-1].ErrorKind)
	}
}

func TestProcessStatus(t *testing.T) {
	start := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	ps := NewProcessStatus(start)
	if got := ps.Uptime(start.Add(5 * time.Minute)); got != 5*time.Minute {
		t.Fatalf("Uptime = %v, want 5m", got)
	}
	if ps.MemoryBytes() <= 0 {
		t.Fatal("expected positive MemoryBytes")
	}
}

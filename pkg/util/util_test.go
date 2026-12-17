package util

import (
	"testing"
	"time"
)

func TestDateHelpersAndMemory(t *testing.T) {
	ts := time.Date(2026, 12, 16, 15, 30, 0, 0, time.UTC) // 2026-12-17 00:30 KST
	if got := DateKST(ts); got != "2026-12-17" {
		t.Fatalf("DateKST() = %q, want 2026-12-17", got)
	}
	if got := DateYMD(ts); got != 20261217 {
		t.Fatalf("DateYMD() = %d, want 20261217", got)
	}
	parsed, ok := ParseYMD(20261217)
	if !ok || parsed.Format("2006-01-02") != "2026-12-17" {
		t.Fatalf("ParseYMD(20261217) = %v, %v", parsed, ok)
	}
	if MemoryBytes() <= 0 {
		t.Fatal("expected positive MemoryBytes")
	}
}

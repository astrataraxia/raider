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

func TestParseYMDBoundaries(t *testing.T) {
	if got, ok := ParseYMD(20240229); !ok || got.Format("2006-01-02") != "2024-02-29" {
		t.Fatalf("ParseYMD(20240229) = %v, %v, want 2024-02-29", got, ok)
	}
	for _, invalid := range []int{20250229, 20260231, 20260431, 9990101, 20261301} {
		if got, ok := ParseYMD(invalid); ok {
			t.Fatalf("ParseYMD(%d) = %v, want invalid", invalid, got)
		}
	}
	fixed := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	if got := DefaultNow(func() time.Time { return fixed })(); !got.Equal(fixed) {
		t.Fatalf("DefaultNow(custom) = %v, want %v", got, fixed)
	}
	if got := DefaultNow(nil)(); got.Location() != time.UTC || got.IsZero() {
		t.Fatalf("DefaultNow(nil) = %v, want non-zero UTC", got)
	}
}

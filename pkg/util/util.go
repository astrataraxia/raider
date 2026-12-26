package util

import (
	"context"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

var seoulLoc = time.FixedZone("KST", 9*60*60)

func SeoulLocation() *time.Location { return seoulLoc }
func DateKST(t time.Time) string    { return t.In(seoulLoc).Format("2006-01-02") }

func DefaultNow(now func() time.Time) func() time.Time {
	if now != nil {
		return now
	}
	return func() time.Time { return time.Now().UTC() }
}

func DateYMD(t time.Time) int {
	k := t.In(seoulLoc)
	return k.Year()*10000 + int(k.Month())*100 + k.Day()
}

func ParseYMD(ymd int) (time.Time, bool) {
	y, m, d := ymd/10000, (ymd/100)%100, ymd%100
	if ymd < 10000101 || ymd > 99991231 || m < 1 || m > 12 || d < 1 || d > 31 {
		return time.Time{}, false
	}
	t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, seoulLoc)
	if t.Year() != y || int(t.Month()) != m || t.Day() != d {
		return time.Time{}, false
	}
	return t, true
}

func Sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func MemoryBytes() int64 {
	if data, err := os.ReadFile("/proc/self/statm"); err == nil {
		if f := strings.Fields(string(data)); len(f) >= 2 {
			if pages, err := strconv.ParseInt(f[1], 10, 64); err == nil && pages > 0 {
				return pages * int64(os.Getpagesize())
			}
		}
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.Sys)
}

func MemoryLimitBytes() *int64 {
	for _, path := range []string{"/sys/fs/cgroup/memory.max", "/sys/fs/cgroup/memory/memory.limit_in_bytes"} {
		if data, err := os.ReadFile(path); err == nil {
			if b, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64); err == nil && b > 0 && b < (1<<60) {
				return &b
			}
		}
	}
	return nil
}

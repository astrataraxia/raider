package status

import (
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type ProcessStatus struct {
	StartedAt time.Time
}

func NewProcessStatus(now time.Time) *ProcessStatus {
	return &ProcessStatus{StartedAt: now}
}

func (p *ProcessStatus) Uptime(now time.Time) time.Duration {
	if now.Before(p.StartedAt) {
		return 0
	}
	return now.Sub(p.StartedAt)
}

func (p *ProcessStatus) MemoryBytes() int64 {
	if rss := readProcRSSBytes(); rss > 0 {
		return rss
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.Sys)
}

func (p *ProcessStatus) MemoryLimitBytes() *int64 {
	if v := readLimitFile("/sys/fs/cgroup/memory.max"); v != nil {
		return v
	}
	return readLimitFile("/sys/fs/cgroup/memory/memory.limit_in_bytes")
}

func readProcRSSBytes() int64 {
	data, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(data))
	if len(fields) < 2 {
		return 0
	}
	pages, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || pages <= 0 {
		return 0
	}
	return pages * int64(os.Getpagesize())
}

func readLimitFile(path string) *int64 {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	text := strings.TrimSpace(string(data))
	if text == "" || text == "max" {
		return nil
	}
	bytes, err := strconv.ParseInt(text, 10, 64)
	if err != nil || bytes <= 0 || bytes >= (1<<60) {
		return nil
	}
	return &bytes
}

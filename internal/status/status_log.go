package status

import (
	"strings"
	"sync"
	"time"
)

const StatusLogCapacity = 30

type StatusEvent struct {
	At        time.Time
	Platform  string
	Operation string
	ErrorKind string
}

type StatusLog struct {
	mu     sync.Mutex
	events []StatusEvent
}

func NewStatusLog() *StatusLog {
	return &StatusLog{
		events: make([]StatusEvent, 0, StatusLogCapacity),
	}
}

func (l *StatusLog) Add(at time.Time, platform, operation, errorKind string) {
	if strings.TrimSpace(platform) == "" || strings.TrimSpace(operation) == "" || strings.TrimSpace(errorKind) == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.events) >= StatusLogCapacity {
		copy(l.events, l.events[1:])
		l.events = l.events[:StatusLogCapacity-1]
	}
	l.events = append(l.events, StatusEvent{
		At:        at,
		Platform:  platform,
		Operation: operation,
		ErrorKind: errorKind,
	})
}

// Recent returns events newest-first.
func (l *StatusLog) Recent() []StatusEvent {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]StatusEvent, len(l.events))
	for i := range l.events {
		out[i] = l.events[len(l.events)-1-i]
	}
	return out
}

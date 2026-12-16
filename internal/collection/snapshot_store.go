package collection

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/astrataraxia/raider/internal/live"
)

const StaleAfter = 20 * time.Minute

type PlatformState struct {
	Platform       live.Platform
	Streams        []live.Stream
	SettledStreams []live.Stream
	LastSuccessAt  *time.Time
	LastAttemptAt  *time.Time
	Error          *ErrorKind
	IsPartial      bool
	LastDuration   *time.Duration
}

func (s PlatformState) AttemptCompleted() bool {
	return s.LastAttemptAt != nil
}

type CollectionSnapshot struct {
	Live       *live.Snapshot
	Platforms  map[live.Platform]PlatformState
	ObservedAt time.Time
	Version    int64
}

func (s *CollectionSnapshot) IsReady() bool {
	if s == nil || len(s.Platforms) == 0 {
		return false
	}
	for _, st := range s.Platforms {
		if !st.AttemptCompleted() {
			return false
		}
	}
	return true
}

func (s *CollectionSnapshot) SettledStreams() []live.Stream {
	if s == nil {
		return nil
	}
	var all []live.Stream
	for _, st := range s.Platforms {
		all = append(all, st.SettledStreams...)
	}
	return live.OrderAndDeduplicate(all)
}

type SnapshotStore struct {
	mu              sync.Mutex
	completeStreams map[live.Platform][]live.Stream
	current         atomic.Pointer[CollectionSnapshot]
}

func NewSnapshotStore(platforms []live.Platform) *SnapshotStore {
	states := make(map[live.Platform]PlatformState, len(platforms))
	complete := make(map[live.Platform][]live.Stream, len(platforms))
	for _, p := range platforms {
		if _, ok := states[p]; ok {
			continue
		}
		states[p] = PlatformState{Platform: p}
		complete[p] = nil
	}
	s := &SnapshotStore{
		completeStreams: complete,
	}
	s.current.Store(buildSnapshot(states, time.Time{}, 0))
	return s
}

func (s *SnapshotStore) Current() *CollectionSnapshot {
	return s.current.Load()
}

func (s *SnapshotStore) ApplySuccess(platform live.Platform, streams []live.Stream, completedAt time.Time, duration *time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	snap := s.current.Load()
	if !canApply(snap, platform, completedAt) {
		return false
	}
	states := cloneStates(snap.Platforms)
	copied := append([]live.Stream(nil), streams...)
	t := completedAt
	states[platform] = PlatformState{
		Platform:       platform,
		Streams:        copied,
		SettledStreams: copied,
		LastSuccessAt:  &t,
		LastAttemptAt:  &t,
		Error:          nil,
		IsPartial:      false,
		LastDuration:   duration,
	}
	s.completeStreams[platform] = copied
	s.current.Store(buildSnapshot(states, completedAt, snap.Version+1))
	return true
}

func (s *SnapshotStore) ApplyPartial(platform live.Platform, streams []live.Stream, observedAt time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()

	snap := s.current.Load()
	if !canApply(snap, platform, observedAt) {
		return
	}
	states := cloneStates(snap.Platforms)
	prev := states[platform]
	prev.Streams = append([]live.Stream(nil), streams...)
	prev.IsPartial = true
	states[platform] = prev
	s.current.Store(buildSnapshot(states, observedAt, snap.Version+1))
}

func (s *SnapshotStore) ApplyFailure(platform live.Platform, kind ErrorKind, completedAt time.Time, duration *time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	snap := s.current.Load()
	if !canApply(snap, platform, completedAt) {
		return false
	}
	states := cloneStates(snap.Platforms)
	prev := states[platform]
	t := completedAt
	k := kind
	prev.Streams = append([]live.Stream(nil), s.completeStreams[platform]...)
	prev.LastAttemptAt = &t
	prev.Error = &k
	prev.IsPartial = false
	prev.LastDuration = duration
	states[platform] = prev
	s.current.Store(buildSnapshot(states, completedAt, snap.Version+1))
	return true
}

func canApply(snap *CollectionSnapshot, platform live.Platform, completedAt time.Time) bool {
	prev, ok := snap.Platforms[platform]
	if !ok {
		return false
	}
	return prev.LastAttemptAt == nil || completedAt.After(*prev.LastAttemptAt)
}

func cloneStates(src map[live.Platform]PlatformState) map[live.Platform]PlatformState {
	dst := make(map[live.Platform]PlatformState, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func buildSnapshot(states map[live.Platform]PlatformState, observedAt time.Time, version int64) *CollectionSnapshot {
	var all []live.Stream
	for _, st := range states {
		all = append(all, st.Streams...)
	}
	return &CollectionSnapshot{
		Live:       live.NewSnapshot(all, observedAt),
		Platforms:  states,
		ObservedAt: observedAt,
		Version:    version,
	}
}

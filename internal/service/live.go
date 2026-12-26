package service

import (
	"context"
	"log/slog"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/astrataraxia/raider/internal/config"
	"github.com/astrataraxia/raider/internal/model"
	"github.com/astrataraxia/raider/pkg/apperr"
	"github.com/astrataraxia/raider/pkg/util"
)

func BuildFeaturedPicks(streams []model.Stream, favorites []model.FavoriteRef, rng *rand.Rand) []model.FeaturedPick {
	if len(streams) == 0 || len(favorites) == 0 {
		return nil
	}
	byCh := make(map[model.ChannelKey]model.FavoriteRef, len(favorites))
	for _, f := range favorites {
		k := model.ChannelKey{Platform: f.Platform, ChannelID: f.ChannelID}
		if _, exists := byCh[k]; !exists {
			byCh[k] = f
		}
	}
	matches := make([]model.Stream, 0, min(len(streams), len(byCh)))
	for _, s := range streams {
		if _, ok := byCh[model.ChannelKey{Platform: s.Platform, ChannelID: s.ChannelID}]; ok {
			matches = append(matches, s)
		}
	}
	if len(matches) == 0 {
		return nil
	}
	intN := rand.IntN
	if rng != nil {
		intN = rng.IntN
	}
	k := min(len(matches), model.MaxFeaturedPicks)
	for i := range k {
		j := i + intN(len(matches)-i)
		matches[i], matches[j] = matches[j], matches[i]
	}
	matches = matches[:k]
	out := make([]model.FeaturedPick, k)
	for i, s := range matches {
		line := byCh[model.ChannelKey{Platform: s.Platform, ChannelID: s.ChannelID}].Category
		if len(s.Tags) > 0 {
			line = s.Tags[0]
		}
		out[i] = model.FeaturedPick{
			Platform:      string(s.Platform),
			PlatformLabel: s.Platform.Label(),
			ChannelID:     s.ChannelID,
			StreamerName:  s.StreamerName,
			Title:         s.Title,
			ThumbnailURL:  s.ThumbnailURL,
			WatchURL:      s.WatchURL,
			Line:          line,
			ViewerCount:   s.ViewerCount,
			Tags:          s.Tags,
		}
	}
	return out
}

type SnapshotStore struct {
	mu       sync.Mutex
	complete map[model.Platform][]model.Stream
	current  atomic.Pointer[model.Snapshot]
}

func NewSnapshotStore(platforms []model.Platform) *SnapshotStore {
	states := make(map[model.Platform]model.PlatformState, len(platforms))
	for _, p := range platforms {
		states[p] = model.PlatformState{Platform: p}
	}
	s := &SnapshotStore{complete: make(map[model.Platform][]model.Stream, len(platforms))}
	s.current.Store(&model.Snapshot{Platforms: states})
	return s
}

func (s *SnapshotStore) Current() *model.Snapshot { return s.current.Load() }

func mergePlatformStreams(states map[model.Platform]model.PlatformState) []model.Stream {
	var merged []model.Stream
	disjoint := true
	total := 0
	for p, st := range states {
		total += len(st.Streams)
		for _, item := range st.Streams {
			if item.Platform != p {
				disjoint = false
				break
			}
		}
	}
	if total == 0 {
		return nil
	}
	if !disjoint {
		all := make([]model.Stream, 0, total)
		for _, st := range states {
			all = append(all, st.Streams...)
		}
		return model.OrderAndDeduplicate(all)
	}
	for _, st := range states {
		if len(st.Streams) == 0 {
			continue
		}
		if len(merged) == 0 {
			merged = slices.Clone(st.Streams)
		} else {
			merged = model.MergeSortedDisjoint(merged, st.Streams)
		}
	}
	return merged
}

func (s *SnapshotStore) update(p model.Platform, at time.Time, updateObservedAt bool, fn func(model.PlatformState) model.PlatformState) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := s.current.Load()
	prev, ok := snap.Platforms[p]
	if !ok || (prev.LastAttemptAt != nil && !at.After(*prev.LastAttemptAt)) {
		return false
	}
	states := maps.Clone(snap.Platforms)
	states[p] = fn(prev)
	observedAt := snap.ObservedAt
	if updateObservedAt {
		observedAt = at
	}
	s.current.Store(&model.Snapshot{
		Streams:    mergePlatformStreams(states),
		Platforms:  states,
		ObservedAt: observedAt,
		Version:    snap.Version + 1,
	})
	return true
}

func (s *SnapshotStore) ApplySuccess(p model.Platform, streams []model.Stream, at time.Time, dur *time.Duration) bool {
	c := model.OrderAndDeduplicate(streams)
	return s.update(p, at, true, func(model.PlatformState) model.PlatformState {
		s.complete[p] = c
		t := at
		return model.PlatformState{Platform: p, Streams: c, SettledStreams: c, LastSuccessAt: &t, LastAttemptAt: &t, LastDuration: dur}
	})
}

func (s *SnapshotStore) ApplyPartial(p model.Platform, streams []model.Stream, at time.Time) {
	c := model.OrderAndDeduplicate(streams)
	s.update(p, at, true, func(prev model.PlatformState) model.PlatformState {
		prev.Streams, prev.IsPartial = c, true
		return prev
	})
}

func (s *SnapshotStore) ApplyFailure(p model.Platform, kind apperr.ErrorKind, at time.Time, dur *time.Duration) bool {
	return s.update(p, at, false, func(prev model.PlatformState) model.PlatformState {
		t, k := at, kind
		prev.Streams, prev.LastAttemptAt, prev.Error, prev.IsPartial, prev.LastDuration = s.complete[p], &t, &k, false, dur
		return prev
	})
}

type PartialPublisher func([]model.Stream)

type Source interface {
	Platform() model.Platform
	Collect(context.Context, PartialPublisher) ([]model.Stream, error)
}

type Worker struct {
	source     Source
	snapshots  *SnapshotStore
	options    config.CollectionOptions
	statusLog  *StatusLog
	now        func() time.Time
	onSuccess  func(context.Context, []model.Stream)
	collecting atomic.Bool
	collectMu  sync.Mutex
}

func NewWorker(src Source, snaps *SnapshotStore, opts config.CollectionOptions, reg *Registry, log *StatusLog, now func() time.Time) *Worker {
	w := &Worker{source: src, snapshots: snaps, options: opts, statusLog: log, now: util.DefaultNow(now)}
	if reg != nil {
		reg.Register(w)
	}
	return w
}

func (w *Worker) SetOnSuccess(fn func(context.Context, []model.Stream)) { w.onSuccess = fn }

func (w *Worker) IsCollecting() bool { return w.collecting.Load() }

func (w *Worker) CollectOnce(ctx context.Context) {
	if !w.collectMu.TryLock() {
		return
	}
	w.collecting.Store(true)
	w.collectLocked(ctx)
}

func (w *Worker) startCollectWithDone(ctx context.Context, onDone func()) bool {
	if !w.collectMu.TryLock() {
		return false
	}
	w.collecting.Store(true)
	go func() {
		if onDone != nil {
			defer onDone()
		}
		w.collectLocked(ctx)
	}()
	return true
}

func (w *Worker) retryBackoff() time.Duration {
	if w.options.RetryMaximumDelay <= 0 {
		return 0
	}
	lo := max(0, int(w.options.RetryMinimumDelay.Milliseconds()))
	hi := max(lo+1, int(w.options.RetryMaximumDelay.Milliseconds())+1)
	return time.Duration(lo+rand.IntN(hi-lo)) * time.Millisecond
}

func (w *Worker) collectLocked(ctx context.Context) {
	defer func() { w.collecting.Store(false); w.collectMu.Unlock() }()
	started, p, timeout := time.Now(), w.source.Platform(), w.options.CollectionTimeout
	if timeout <= 0 {
		timeout = 3 * time.Minute
	}
	partial := func(part []model.Stream) { w.snapshots.ApplyPartial(p, part, w.now()) }
	for attempt := range 2 {
		aCtx, cancel := context.WithTimeout(ctx, timeout)
		streams, err := w.source.Collect(aCtx, partial)
		cancel()
		if err == nil {
			dur, finishedAt := time.Since(started), w.now()
			w.snapshots.ApplySuccess(p, streams, finishedAt, &dur)
			w.recordRun(model.CollectionRun{At: finishedAt, Platform: p, Streams: len(streams), Duration: dur})
			slog.Info("Platform collection completed", "platform", p.DisplayName(), "streams", len(streams), "ms", dur.Milliseconds())
			if w.onSuccess != nil {
				w.onSuccess(ctx, streams)
			}
			return
		}
		ce := apperr.ClassifyRequest(p.DisplayName(), err, ctx)
		if attempt == 0 && ce.Kind.CanRetryImmediately() && ctx.Err() == nil {
			w.logStatus(p.Label(), "collect 재시도", string(ce.Kind))
			if d := w.retryBackoff(); d > 0 && !util.Sleep(ctx, d) {
				return
			}
			continue
		}
		dur, finishedAt := time.Since(started), w.now()
		w.snapshots.ApplyFailure(p, ce.Kind, finishedAt, &dur)
		w.recordRun(model.CollectionRun{At: finishedAt, Platform: p, Duration: dur, ErrorKind: string(ce.Kind)})
		slog.Warn("Platform collection failed", "platform", p.DisplayName(), "errorKind", ce.Kind, "ms", dur.Milliseconds())
		w.logStatus(p.Label(), "collect", string(ce.Kind))
		return
	}
}

func (w *Worker) logStatus(platform, op, errKind string) {
	if w.statusLog != nil {
		w.statusLog.Add(w.now(), platform, op, errKind)
	}
}

func (w *Worker) recordRun(run model.CollectionRun) {
	if w.statusLog != nil {
		w.statusLog.RecordRun(run)
	}
}

func (w *Worker) Run(ctx context.Context) {
	if !w.options.Enabled {
		return
	}
	poll := w.options.PollInterval
	if poll <= 0 {
		poll = 10 * time.Minute
	}
	for {
		w.CollectOnce(ctx)
		if !util.Sleep(ctx, poll) {
			return
		}
	}
}

type Registry struct {
	mu      sync.Mutex
	workers []*Worker
	baseCtx context.Context
	wg      sync.WaitGroup
}

func NewRegistry() *Registry { return &Registry{baseCtx: context.Background()} }

func (r *Registry) SetContext(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	r.mu.Lock()
	r.baseCtx = ctx
	r.mu.Unlock()
}

func (r *Registry) Register(w *Worker) {
	if w != nil {
		r.mu.Lock()
		r.workers = append(r.workers, w)
		r.mu.Unlock()
	}
}

func (r *Registry) TriggerCollectAll() {
	r.mu.Lock()
	ws := slices.Clone(r.workers)
	ctx := r.baseCtx
	r.mu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	for _, w := range ws {
		r.wg.Add(1)
		if !w.startCollectWithDone(ctx, r.wg.Done) {
			r.wg.Done()
		}
	}
}

func (r *Registry) Wait() { r.wg.Wait() }

func (r *Registry) IsAnyCollecting() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.ContainsFunc(r.workers, (*Worker).IsCollecting)
}

type ringBuffer[T any] struct {
	buf   []T
	head  int
	count int
}

func newRingBuffer[T any](capacity int) ringBuffer[T] {
	return ringBuffer[T]{buf: make([]T, capacity)}
}

func (r *ringBuffer[T]) push(item T) {
	capLen := len(r.buf)
	if r.count < capLen {
		r.buf[(r.head+r.count)%capLen] = item
		r.count++
		return
	}
	r.buf[r.head] = item
	r.head = (r.head + 1) % capLen
}

func (r *ringBuffer[T]) recent() []T {
	if r.count == 0 {
		return nil
	}
	capLen := len(r.buf)
	out := make([]T, r.count)
	for i := range r.count {
		out[i] = r.buf[(r.head+r.count-1-i)%capLen]
	}
	return out
}

type StatusLog struct {
	mu     sync.Mutex
	events ringBuffer[model.StatusEvent]
	runs   ringBuffer[model.CollectionRun]
}

func NewStatusLog() *StatusLog {
	return &StatusLog{
		events: newRingBuffer[model.StatusEvent](model.StatusLogCapacity),
		runs:   newRingBuffer[model.CollectionRun](model.CollectionRunCapacity),
	}
}

func (l *StatusLog) Add(at time.Time, platform, operation, errorKind string) {
	if strings.TrimSpace(platform) == "" || strings.TrimSpace(operation) == "" || strings.TrimSpace(errorKind) == "" {
		return
	}
	l.mu.Lock()
	l.events.push(model.StatusEvent{At: at, Platform: platform, Operation: operation, ErrorKind: errorKind})
	l.mu.Unlock()
}

func (l *StatusLog) Recent() []model.StatusEvent {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.events.recent()
}

func (l *StatusLog) RecordRun(run model.CollectionRun) {
	l.mu.Lock()
	l.runs.push(run)
	l.mu.Unlock()
}

func (l *StatusLog) RecentRuns() []model.CollectionRun {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.runs.recent()
}

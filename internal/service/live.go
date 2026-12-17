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
	type key struct {
		p  model.Platform
		id string
	}
	byCh := make(map[key]model.FavoriteRef, len(favorites))
	for _, f := range favorites {
		if k := (key{f.Platform, f.ChannelID}); byCh[k].ChannelID == "" {
			byCh[k] = f
		}
	}
	var matches []model.Stream
	for _, s := range streams {
		if _, ok := byCh[key{s.Platform, s.ChannelID}]; ok {
			matches = append(matches, s)
		}
	}
	if len(matches) == 0 {
		return nil
	}
	shuffle := rand.Shuffle
	if rng != nil {
		shuffle = rng.Shuffle
	}
	shuffle(len(matches), func(i, j int) { matches[i], matches[j] = matches[j], matches[i] })
	matches = matches[:min(len(matches), model.MaxFeaturedPicks)]
	out := make([]model.FeaturedPick, len(matches))
	for i, s := range matches {
		line := byCh[key{s.Platform, s.ChannelID}].Category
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

func (s *SnapshotStore) update(p model.Platform, at time.Time, fn func(model.PlatformState) model.PlatformState) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := s.current.Load()
	prev, ok := snap.Platforms[p]
	if !ok || (prev.LastAttemptAt != nil && !at.After(*prev.LastAttemptAt)) {
		return false
	}
	states := maps.Clone(snap.Platforms)
	states[p] = fn(prev)
	var all []model.Stream
	for _, st := range states {
		all = append(all, st.Streams...)
	}
	s.current.Store(&model.Snapshot{
		Streams:    model.OrderAndDeduplicate(all),
		Platforms:  states,
		ObservedAt: at,
		Version:    snap.Version + 1,
	})
	return true
}

func (s *SnapshotStore) ApplySuccess(p model.Platform, streams []model.Stream, at time.Time, dur *time.Duration) bool {
	c := slices.Clone(streams)
	return s.update(p, at, func(model.PlatformState) model.PlatformState {
		s.complete[p] = c
		t := at
		return model.PlatformState{Platform: p, Streams: c, SettledStreams: c, LastSuccessAt: &t, LastAttemptAt: &t, LastDuration: dur}
	})
}

func (s *SnapshotStore) ApplyPartial(p model.Platform, streams []model.Stream, at time.Time) {
	c := slices.Clone(streams)
	s.update(p, at, func(prev model.PlatformState) model.PlatformState {
		prev.Streams, prev.IsPartial = c, true
		return prev
	})
}

func (s *SnapshotStore) ApplyFailure(p model.Platform, kind apperr.ErrorKind, at time.Time, dur *time.Duration) bool {
	return s.update(p, at, func(prev model.PlatformState) model.PlatformState {
		t, k := at, kind
		prev.Streams, prev.LastAttemptAt, prev.Error, prev.IsPartial, prev.LastDuration = slices.Clone(s.complete[p]), &t, &k, false, dur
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
	collecting atomic.Bool
	collectMu  sync.Mutex
}

func NewWorker(src Source, snaps *SnapshotStore, opts config.CollectionOptions, reg *Registry, log *StatusLog, now func() time.Time) *Worker {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	w := &Worker{source: src, snapshots: snaps, options: opts, statusLog: log, now: now}
	if reg != nil {
		reg.Register(w)
	}
	return w
}

func (w *Worker) IsCollecting() bool { return w.collecting.Load() }

func (w *Worker) CollectOnce(ctx context.Context) {
	if !w.collectMu.TryLock() {
		return
	}
	w.collecting.Store(true)
	w.collectLocked(ctx)
}

func (w *Worker) StartCollectOnce(ctx context.Context) bool {
	if !w.collectMu.TryLock() {
		return false
	}
	w.collecting.Store(true)
	go w.collectLocked(ctx)
	return true
}

func (w *Worker) collectLocked(ctx context.Context) {
	defer func() { w.collecting.Store(false); w.collectMu.Unlock() }()
	started, p, timeout := time.Now(), w.source.Platform(), w.options.CollectionTimeout
	if timeout <= 0 {
		timeout = 3 * time.Minute
	}
	for attempt := range 2 {
		aCtx, cancel := context.WithTimeout(ctx, timeout)
		streams, err := w.source.Collect(aCtx, func(part []model.Stream) { w.snapshots.ApplyPartial(p, part, w.now()) })
		cancel()
		if err == nil {
			dur := time.Since(started)
			w.snapshots.ApplySuccess(p, streams, w.now(), &dur)
			slog.Info("Platform collection completed", "platform", p.DisplayName(), "streams", len(streams), "ms", dur.Milliseconds())
			return
		}
		ce := apperr.ClassifyRequest(p.DisplayName(), err, ctx)
		if attempt == 0 && ce.Kind.CanRetryImmediately() && ctx.Err() == nil {
			if w.statusLog != nil {
				w.statusLog.Add(w.now(), p.Label(), "collect 재시도", string(ce.Kind))
			}
			if w.options.RetryMaximumDelay > 0 {
				lo := max(0, int(w.options.RetryMinimumDelay.Milliseconds()))
				hi := max(lo+1, int(w.options.RetryMaximumDelay.Milliseconds())+1)
				if !util.Sleep(ctx, time.Duration(lo+rand.IntN(hi-lo))*time.Millisecond) {
					return
				}
			}
			continue
		}
		dur := time.Since(started)
		w.snapshots.ApplyFailure(p, ce.Kind, w.now(), &dur)
		slog.Warn("Platform collection failed", "platform", p.DisplayName(), "errorKind", ce.Kind, "ms", dur.Milliseconds())
		if w.statusLog != nil {
			w.statusLog.Add(w.now(), p.Label(), "collect", string(ce.Kind))
		}
		return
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
}

func NewRegistry() *Registry { return &Registry{} }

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
	r.mu.Unlock()
	for _, w := range ws {
		w.StartCollectOnce(context.Background())
	}
}

func (r *Registry) IsAnyCollecting() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.ContainsFunc(r.workers, (*Worker).IsCollecting)
}

type StatusLog struct {
	mu     sync.Mutex
	events []model.StatusEvent
}

func NewStatusLog() *StatusLog {
	return &StatusLog{events: make([]model.StatusEvent, 0, model.StatusLogCapacity)}
}

func (l *StatusLog) Add(at time.Time, platform, operation, errorKind string) {
	if strings.TrimSpace(platform) == "" || strings.TrimSpace(operation) == "" || strings.TrimSpace(errorKind) == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.events) >= model.StatusLogCapacity {
		l.events = l.events[1:]
	}
	l.events = append(l.events, model.StatusEvent{At: at, Platform: platform, Operation: operation, ErrorKind: errorKind})
}

func (l *StatusLog) Recent() []model.StatusEvent {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := slices.Clone(l.events)
	slices.Reverse(out)
	return out
}

package collection

import (
	"context"
	"log/slog"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"time"

	"github.com/astrataraxia/raider/internal/config"
	"github.com/astrataraxia/raider/internal/live"
	"github.com/astrataraxia/raider/internal/status"
)

type PartialPublisher func(streams []live.Stream)

type LiveSource interface {
	Platform() live.Platform
	Collect(ctx context.Context, publishPartial PartialPublisher) ([]live.Stream, error)
}

type Worker struct {
	source     LiveSource
	snapshots  *SnapshotStore
	options    config.CollectionOptions
	statusLog  *status.StatusLog
	now        func() time.Time
	collecting atomic.Bool
	collectMu  sync.Mutex
}

func NewWorker(
	source LiveSource,
	snapshots *SnapshotStore,
	options config.CollectionOptions,
	registry *Registry,
	statusLog *status.StatusLog,
	now func() time.Time,
) *Worker {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	w := &Worker{
		source:    source,
		snapshots: snapshots,
		options:   options,
		statusLog: statusLog,
		now:       now,
	}
	if registry != nil {
		registry.Register(w)
	}
	return w
}

func (w *Worker) IsCollecting() bool {
	return w.collecting.Load()
}

func (w *Worker) CollectOnce(ctx context.Context) {
	if !w.collectMu.TryLock() {
		return
	}
	w.collecting.Store(true)
	defer func() {
		w.collecting.Store(false)
		w.collectMu.Unlock()
	}()

	started := time.Now()
	platform := w.source.Platform()

	for attempt := 0; attempt < 2; attempt++ {
		timeout := w.options.CollectionTimeout
		if timeout <= 0 {
			timeout = 3 * time.Minute
		}
		attemptCtx, cancel := context.WithTimeout(ctx, timeout)
		streams, err := w.source.Collect(attemptCtx, func(partial []live.Stream) {
			w.snapshots.ApplyPartial(platform, partial, w.now())
		})
		cancel()

		if err == nil {
			dur := time.Since(started)
			w.snapshots.ApplySuccess(platform, streams, w.now(), &dur)
			slog.Info("Platform collection completed",
				"platform", platform.DisplayName(),
				"result", "Success",
				"streamCount", len(streams),
				"durationMs", dur.Milliseconds())
			return
		}

		ce := ClassifyRequestError(platform.DisplayName(), err, ctx)
		if attempt == 0 && ce.Kind.CanRetryImmediately() && ctx.Err() == nil {
			slog.Warn("Retrying platform collection",
				"platform", platform.DisplayName(),
				"operation", "collect",
				"errorKind", ce.Kind,
				"retryAttempt", attempt+1)
			if w.statusLog != nil {
				w.statusLog.Add(w.now(), platform.Label(), "collect 재시도", string(ce.Kind))
			}
			if !w.delayBeforeRetry(ctx) {
				return
			}
			continue
		}

		dur := time.Since(started)
		w.snapshots.ApplyFailure(platform, ce.Kind, w.now(), &dur)
		slog.Warn("Platform collection completed",
			"platform", platform.DisplayName(),
			"result", "Failure",
			"errorKind", ce.Kind,
			"durationMs", dur.Milliseconds())
		if w.statusLog != nil {
			w.statusLog.Add(w.now(), platform.Label(), "collect", string(ce.Kind))
		}
		return
	}
}

func (w *Worker) Run(ctx context.Context) {
	if !w.options.Enabled {
		return
	}
	pollInterval := w.options.PollInterval
	if pollInterval <= 0 {
		pollInterval = 10 * time.Minute
	}

	for {
		w.CollectOnce(ctx)
		timer := time.NewTimer(pollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (w *Worker) delayBeforeRetry(ctx context.Context) bool {
	if w.options.RetryMaximumDelay <= 0 {
		return true
	}
	minMs := max(0, int(w.options.RetryMinimumDelay.Milliseconds()))
	maxMs := max(minMs+1, int(w.options.RetryMaximumDelay.Milliseconds())+1)
	delay := time.Duration(minMs+rand.IntN(maxMs-minMs)) * time.Millisecond
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

type Registry struct {
	mu      sync.Mutex
	workers []*Worker
}

func NewRegistry() *Registry {
	return &Registry{}
}

func (r *Registry) Register(w *Worker) {
	if w == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.workers = append(r.workers, w)
}

func (r *Registry) TriggerCollectAll() {
	r.mu.Lock()
	snapshot := append([]*Worker(nil), r.workers...)
	r.mu.Unlock()

	for _, w := range snapshot {
		go w.CollectOnce(context.Background())
	}
}

func (r *Registry) IsAnyCollecting() bool {
	r.mu.Lock()
	snapshot := append([]*Worker(nil), r.workers...)
	r.mu.Unlock()

	for _, w := range snapshot {
		if w.IsCollecting() {
			return true
		}
	}
	return false
}

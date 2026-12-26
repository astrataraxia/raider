package service

import (
	"context"
	"math/rand/v2"
	"net/http"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astrataraxia/raider/internal/config"
	"github.com/astrataraxia/raider/internal/model"
	"github.com/astrataraxia/raider/pkg/apperr"
)

type stubSource struct {
	platform model.Platform
	fn       func(ctx context.Context, publish PartialPublisher) ([]model.Stream, error)
}

func (s *stubSource) Platform() model.Platform { return s.platform }
func (s *stubSource) Collect(ctx context.Context, publish PartialPublisher) ([]model.Stream, error) {
	return s.fn(ctx, publish)
}

func TestBuildFeaturedPicks(t *testing.T) {
	now := time.Now().UTC()
	var streams []model.Stream
	var favs []model.FavoriteRef
	for i := 0; i < 15; i++ {
		id := string(rune('a' + i))
		s, err := model.NewStream(model.PlatformChzzk, id, id, "name-"+id, "title-"+id, 10+i, "", "https://chzzk.naver.com/live/"+id, nil, now)
		if err != nil {
			t.Fatal(err)
		}
		streams = append(streams, s)
		favs = append(favs, model.FavoriteRef{Platform: model.PlatformChzzk, ChannelID: id, Category: "기본"})
	}

	rng := rand.New(rand.NewPCG(1, 2))
	picks := BuildFeaturedPicks(streams, favs, rng)
	if len(picks) != model.MaxFeaturedPicks {
		t.Fatalf("picks len = %d, want %d", len(picks), model.MaxFeaturedPicks)
	}
	if picks[0].Line != "기본" {
		t.Fatalf("expected fallback line '기본', got %q", picks[0].Line)
	}
}

func TestSnapshotStorePartialAndFailurePreservesSettled(t *testing.T) {
	store := NewSnapshotStore(model.AllPlatforms)
	if store.Current().IsReady() {
		t.Fatal("expected not ready initially")
	}

	t1 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	s1, _ := model.NewStream(model.PlatformChzzk, "b1", "c1", "A", "T1", 100, "", "https://chzzk.naver.com/live/c1", nil, t1)
	store.ApplySuccess(model.PlatformChzzk, []model.Stream{s1}, t1, nil)

	t2 := t1.Add(time.Second)
	s2, _ := model.NewStream(model.PlatformChzzk, "b2", "c2", "B", "T2", 50, "", "https://chzzk.naver.com/live/c2", nil, t2)
	store.ApplyPartial(model.PlatformChzzk, []model.Stream{s2}, t2)

	cur := store.Current()
	if !cur.Platforms[model.PlatformChzzk].IsPartial {
		t.Fatal("expected partial flag")
	}
	if len(cur.SettledStreams()) != 1 || cur.SettledStreams()[0].BroadcastID != "b1" {
		t.Fatalf("expected settled streams to stay b1, got %+v", cur.SettledStreams())
	}

	t3 := t2.Add(time.Second)
	store.ApplyFailure(model.PlatformChzzk, apperr.ErrNetwork, t3, nil)
	cur = store.Current()
	if cur.Platforms[model.PlatformChzzk].IsPartial {
		t.Fatal("expected partial cleared on failure")
	}
	if !cur.ObservedAt.Equal(t2) {
		t.Fatalf("expected failure to preserve ObservedAt=%v, got %v", t2, cur.ObservedAt)
	}
	if len(cur.Streams) != 1 || cur.Streams[0].BroadcastID != "b1" {
		t.Fatalf("expected streams restored to completeStreams, got %+v", cur.Streams)
	}

	if store.ApplySuccess(model.PlatformChzzk, nil, t1, nil) {
		t.Fatal("expected out-of-order timestamp to be rejected")
	}
}

func TestWorkerRetriesTransientErrors(t *testing.T) {
	store := NewSnapshotStore([]model.Platform{model.PlatformChzzk})
	slogBuf := NewStatusLog()
	var calls atomic.Int32
	src := &stubSource{
		platform: model.PlatformChzzk,
		fn: func(ctx context.Context, publish PartialPublisher) ([]model.Stream, error) {
			if calls.Add(1) == 1 {
				return nil, apperr.HTTP("Chzzk", http.StatusInternalServerError)
			}
			s, _ := model.NewStream(model.PlatformChzzk, "b1", "c1", "A", "T", 10, "", "https://chzzk.naver.com/live/c1", nil, time.Now().UTC())
			return []model.Stream{s}, nil
		},
	}

	w := NewWorker(src, store, config.CollectionOptions{
		Enabled:           true,
		CollectionTimeout: 5 * time.Second,
		RetryMinimumDelay: time.Millisecond,
		RetryMaximumDelay: 2 * time.Millisecond,
	}, nil, slogBuf, nil)
	hookCount := 0
	w.SetOnSuccess(func(_ context.Context, streams []model.Stream) { hookCount = len(streams) })

	w.CollectOnce(context.Background())
	if calls.Load() != 2 || hookCount != 1 {
		t.Fatalf("calls = %d hookCount = %d, want 2 and 1", calls.Load(), hookCount)
	}
	if !store.Current().IsReady() || len(store.Current().Streams) != 1 {
		t.Fatalf("expected success after retry, got %+v", store.Current())
	}
	recent := slogBuf.Recent()
	if len(recent) != 1 || recent[0].Operation != "collect 재시도" {
		t.Fatalf("expected retry log entry, got %+v", recent)
	}
}

func TestStatusLogCapacity(t *testing.T) {
	l := NewStatusLog()
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

	l.Add(base, "", "collect", "Network")
	if len(l.Recent()) != 0 {
		t.Fatal("expected empty platform to be ignored")
	}

	for i := 0; i < model.StatusLogCapacity+5; i++ {
		l.Add(base.Add(time.Duration(i)*time.Second), "CHZZK", "collect", "Err"+strconv.Itoa(i))
	}

	recent := l.Recent()
	if len(recent) != model.StatusLogCapacity {
		t.Fatalf("len = %d, want %d", len(recent), model.StatusLogCapacity)
	}
	if recent[0].ErrorKind != "Err34" || recent[len(recent)-1].ErrorKind != "Err5" {
		t.Fatalf("unexpected order: first=%s last=%s", recent[0].ErrorKind, recent[len(recent)-1].ErrorKind)
	}
}

func TestWorkerRunPollsRepeatedly(t *testing.T) {
	store := NewSnapshotStore([]model.Platform{model.PlatformChzzk})
	var calls atomic.Int32
	reached := make(chan struct{})
	src := &stubSource{
		platform: model.PlatformChzzk,
		fn: func(ctx context.Context, publish PartialPublisher) ([]model.Stream, error) {
			n := calls.Add(1)
			s, _ := model.NewStream(model.PlatformChzzk, "b1", "c1", "A", "T", int(n), "", "https://chzzk.naver.com/live/c1", nil, time.Now().UTC())
			if n == 3 {
				close(reached)
			}
			return []model.Stream{s}, nil
		},
	}

	w := NewWorker(src, store, config.CollectionOptions{
		Enabled:           true,
		PollInterval:      5 * time.Millisecond,
		CollectionTimeout: time.Second,
	}, nil, nil, nil)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.Run(ctx)
	}()

	select {
	case <-reached:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatalf("Worker.Run did not poll repeatedly: calls=%d, want >= 3", calls.Load())
	}
	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Worker.Run did not stop after context cancellation")
	}

	if v := store.Current().Version; v < 3 {
		t.Fatalf("snapshot version = %d, want >= 3", v)
	}
}

func TestRegistryTriggerCollectAllMarksCollectingImmediately(t *testing.T) {
	store := NewSnapshotStore([]model.Platform{model.PlatformChzzk})
	reg := NewRegistry()
	var calls atomic.Int32
	release := make(chan struct{})
	finished := make(chan struct{})

	src := &stubSource{
		platform: model.PlatformChzzk,
		fn: func(ctx context.Context, publish PartialPublisher) ([]model.Stream, error) {
			calls.Add(1)
			<-release
			s, _ := model.NewStream(model.PlatformChzzk, "b1", "c1", "A", "T", 10, "", "https://chzzk.naver.com/live/c1", nil, time.Now().UTC())
			return []model.Stream{s}, nil
		},
	}

	NewWorker(src, store, config.CollectionOptions{
		Enabled:           true,
		CollectionTimeout: time.Second,
	}, reg, nil, nil)

	reg.TriggerCollectAll()
	if !reg.IsAnyCollecting() {
		close(release)
		t.Fatal("expected IsAnyCollecting() to be true immediately after TriggerCollectAll()")
	}

	// Second trigger while collecting should be ignored.
	reg.TriggerCollectAll()
	close(release)

	go func() {
		for reg.IsAnyCollecting() {
			time.Sleep(time.Millisecond)
		}
		close(finished)
	}()

	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not finish collecting")
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", calls.Load())
	}
	if !store.Current().IsReady() {
		t.Fatal("expected snapshot store to be ready after triggered collection")
	}
}

func TestRunHistoryAndHook(t *testing.T) {
	log := NewStatusLog()
	base := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	for i := range model.CollectionRunCapacity + 3 {
		log.RecordRun(model.CollectionRun{At: base.Add(time.Duration(i) * time.Second), Platform: model.PlatformChzzk, Streams: i})
	}
	runs := log.RecentRuns()
	if len(runs) != model.CollectionRunCapacity || runs[0].Streams != model.CollectionRunCapacity+2 || runs[len(runs)-1].Streams != 3 {
		t.Fatalf("unexpected ring buffer runs: len=%d first=%+v last=%+v", len(runs), runs[0], runs[len(runs)-1])
	}
}

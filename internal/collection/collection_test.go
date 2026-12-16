package collection

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astrataraxia/raider/internal/config"
	"github.com/astrataraxia/raider/internal/live"
	"github.com/astrataraxia/raider/internal/status"
)

type stubSource struct {
	platform live.Platform
	fn       func(ctx context.Context, publish PartialPublisher) ([]live.Stream, error)
}

func (s *stubSource) Platform() live.Platform { return s.platform }
func (s *stubSource) Collect(ctx context.Context, publish PartialPublisher) ([]live.Stream, error) {
	return s.fn(ctx, publish)
}

func TestSnapshotStorePartialAndFailurePreservesSettled(t *testing.T) {
	store := NewSnapshotStore([]live.Platform{live.PlatformChzzk, live.PlatformSoop})
	if store.Current().IsReady() {
		t.Fatal("expected not ready initially")
	}

	t1 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	s1, _ := live.NewStream(live.PlatformChzzk, "b1", "c1", "A", "T1", 100, "", "https://chzzk.naver.com/live/c1", nil, t1)
	store.ApplySuccess(live.PlatformChzzk, []live.Stream{s1}, t1, nil)

	t2 := t1.Add(time.Second)
	s2, _ := live.NewStream(live.PlatformChzzk, "b2", "c2", "B", "T2", 50, "", "https://chzzk.naver.com/live/c2", nil, t2)
	store.ApplyPartial(live.PlatformChzzk, []live.Stream{s2}, t2)

	cur := store.Current()
	if !cur.Platforms[live.PlatformChzzk].IsPartial {
		t.Fatal("expected partial flag")
	}
	if len(cur.SettledStreams()) != 1 || cur.SettledStreams()[0].BroadcastID != "b1" {
		t.Fatalf("expected settled streams to stay b1, got %+v", cur.SettledStreams())
	}

	t3 := t2.Add(time.Second)
	store.ApplyFailure(live.PlatformChzzk, ErrNetwork, t3, nil)
	cur = store.Current()
	if cur.Platforms[live.PlatformChzzk].IsPartial {
		t.Fatal("expected partial cleared on failure")
	}
	if len(cur.Live.Streams) != 1 || cur.Live.Streams[0].BroadcastID != "b1" {
		t.Fatalf("expected streams restored to completeStreams, got %+v", cur.Live.Streams)
	}

	// Out-of-order rejection
	if store.ApplySuccess(live.PlatformChzzk, nil, t1, nil) {
		t.Fatal("expected out-of-order timestamp to be rejected")
	}
}

func TestWorkerRetriesTransientErrors(t *testing.T) {
	store := NewSnapshotStore([]live.Platform{live.PlatformChzzk})
	slogBuf := status.NewStatusLog()
	var calls atomic.Int32
	src := &stubSource{
		platform: live.PlatformChzzk,
		fn: func(ctx context.Context, publish PartialPublisher) ([]live.Stream, error) {
			n := calls.Add(1)
			if n == 1 {
				return nil, HTTPError("Chzzk", http.StatusInternalServerError)
			}
			s, _ := live.NewStream(live.PlatformChzzk, "b1", "c1", "A", "T", 10, "", "https://chzzk.naver.com/live/c1", nil, time.Now().UTC())
			return []live.Stream{s}, nil
		},
	}

	w := NewWorker(src, store, config.CollectionOptions{
		Enabled:           true,
		CollectionTimeout: 5 * time.Second,
		RetryMinimumDelay: time.Millisecond,
		RetryMaximumDelay: 2 * time.Millisecond,
	}, nil, slogBuf, nil)

	w.CollectOnce(context.Background())
	if calls.Load() != 2 {
		t.Fatalf("calls = %d, want 2", calls.Load())
	}
	if !store.Current().IsReady() || len(store.Current().Live.Streams) != 1 {
		t.Fatalf("expected success after retry, got %+v", store.Current())
	}
	recent := slogBuf.Recent()
	if len(recent) != 1 || recent[0].Operation != "collect 재시도" {
		t.Fatalf("expected retry log entry, got %+v", recent)
	}
}

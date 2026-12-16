package live

import (
	"context"
	"math/rand/v2"
	"net/http"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/astrataraxia/raider/internal/config"
)

type stubSource struct {
	platform Platform
	fn       func(ctx context.Context, publish PartialPublisher) ([]Stream, error)
}

func (s *stubSource) Platform() Platform { return s.platform }
func (s *stubSource) Collect(ctx context.Context, publish PartialPublisher) ([]Stream, error) {
	return s.fn(ctx, publish)
}

func TestSnapshotOrderDedupAndSearch(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

	s1, err := NewStream(PlatformChzzk, "b1", "c1", "스트리머A", "게임 방송", 100, "https://img/1.jpg", "https://chzzk.naver.com/live/c1", []string{"RPG", "rpg", "신작"}, now)
	if err != nil {
		t.Fatal(err)
	}
	s1Better, err := NewStream(PlatformChzzk, "b1", "c1", "스트리머A", "게임 방송", 250, "", "https://chzzk.naver.com/live/c1", []string{"RPG"}, now)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := NewStream(PlatformSoop, "b2", "c2", "비제이B", "저챗", 250, "", "https://play.sooplive.com/c2/b2", []string{"토크"}, now)
	if err != nil {
		t.Fatal(err)
	}

	snap := NewSnapshot([]Stream{s1, s2, s1Better}, now)
	if len(snap.Streams) != 2 {
		t.Fatalf("Streams len = %d, want 2", len(snap.Streams))
	}
	if snap.Streams[0].Platform != PlatformChzzk || snap.Streams[0].ViewerCount != 250 {
		t.Fatalf("unexpected first stream: %+v", snap.Streams[0])
	}
	if len(s1.Tags) != 2 {
		t.Fatalf("expected case-insensitive tag dedup, got %v", s1.Tags)
	}

	res := snap.Search(nil, "rpg", "")
	if len(res) != 1 || res[0].ChannelID != "c1" {
		t.Fatalf("tag search failed: %+v", res)
	}
	soop := PlatformSoop
	res = snap.Search(&soop, "", "저챗")
	if len(res) != 1 || res[0].ChannelID != "c2" {
		t.Fatalf("platform+query search failed: %+v", res)
	}
}

func TestBuildFeaturedPicks(t *testing.T) {
	now := time.Now().UTC()
	var streams []Stream
	var favs []FavoriteRef
	for i := 0; i < 15; i++ {
		id := string(rune('a' + i))
		s, err := NewStream(PlatformChzzk, id, id, "name-"+id, "title-"+id, 10+i, "", "https://chzzk.naver.com/live/"+id, nil, now)
		if err != nil {
			t.Fatal(err)
		}
		streams = append(streams, s)
		favs = append(favs, FavoriteRef{Platform: PlatformChzzk, ChannelID: id, Category: "기본"})
	}

	rng := rand.New(rand.NewPCG(1, 2))
	picks := BuildFeaturedPicks(streams, favs, rng)
	if len(picks) != MaxFeaturedPicks {
		t.Fatalf("picks len = %d, want %d", len(picks), MaxFeaturedPicks)
	}
	if picks[0].Line != "기본" {
		t.Fatalf("expected fallback line '기본', got %q", picks[0].Line)
	}
}

func TestSnapshotStorePartialAndFailurePreservesSettled(t *testing.T) {
	store := NewSnapshotStore(AllPlatforms)
	if store.Current().IsReady() {
		t.Fatal("expected not ready initially")
	}

	t1 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	s1, _ := NewStream(PlatformChzzk, "b1", "c1", "A", "T1", 100, "", "https://chzzk.naver.com/live/c1", nil, t1)
	store.ApplySuccess(PlatformChzzk, []Stream{s1}, t1, nil)

	t2 := t1.Add(time.Second)
	s2, _ := NewStream(PlatformChzzk, "b2", "c2", "B", "T2", 50, "", "https://chzzk.naver.com/live/c2", nil, t2)
	store.ApplyPartial(PlatformChzzk, []Stream{s2}, t2)

	cur := store.Current()
	if !cur.Platforms[PlatformChzzk].IsPartial {
		t.Fatal("expected partial flag")
	}
	if len(cur.SettledStreams()) != 1 || cur.SettledStreams()[0].BroadcastID != "b1" {
		t.Fatalf("expected settled streams to stay b1, got %+v", cur.SettledStreams())
	}

	t3 := t2.Add(time.Second)
	store.ApplyFailure(PlatformChzzk, ErrNetwork, t3, nil)
	cur = store.Current()
	if cur.Platforms[PlatformChzzk].IsPartial {
		t.Fatal("expected partial cleared on failure")
	}
	if len(cur.Streams) != 1 || cur.Streams[0].BroadcastID != "b1" {
		t.Fatalf("expected streams restored to completeStreams, got %+v", cur.Streams)
	}

	if store.ApplySuccess(PlatformChzzk, nil, t1, nil) {
		t.Fatal("expected out-of-order timestamp to be rejected")
	}
}

func TestWorkerRetriesTransientErrors(t *testing.T) {
	store := NewSnapshotStore([]Platform{PlatformChzzk})
	slogBuf := NewStatusLog()
	var calls atomic.Int32
	src := &stubSource{
		platform: PlatformChzzk,
		fn: func(ctx context.Context, publish PartialPublisher) ([]Stream, error) {
			if calls.Add(1) == 1 {
				return nil, HTTPError("Chzzk", http.StatusInternalServerError)
			}
			s, _ := NewStream(PlatformChzzk, "b1", "c1", "A", "T", 10, "", "https://chzzk.naver.com/live/c1", nil, time.Now().UTC())
			return []Stream{s}, nil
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
	if !store.Current().IsReady() || len(store.Current().Streams) != 1 {
		t.Fatalf("expected success after retry, got %+v", store.Current())
	}
	recent := slogBuf.Recent()
	if len(recent) != 1 || recent[0].Operation != "collect 재시도" {
		t.Fatalf("expected retry log entry, got %+v", recent)
	}
}

func TestStatusLogCapacityAndMemory(t *testing.T) {
	l := NewStatusLog()
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

	l.Add(base, "", "collect", "Network")
	if len(l.Recent()) != 0 {
		t.Fatal("expected empty platform to be ignored")
	}

	for i := 0; i < StatusLogCapacity+5; i++ {
		l.Add(base.Add(time.Duration(i)*time.Second), "CHZZK", "collect", "Err"+strconv.Itoa(i))
	}

	recent := l.Recent()
	if len(recent) != StatusLogCapacity {
		t.Fatalf("len = %d, want %d", len(recent), StatusLogCapacity)
	}
	if recent[0].ErrorKind != "Err34" || recent[len(recent)-1].ErrorKind != "Err5" {
		t.Fatalf("unexpected order: first=%s last=%s", recent[0].ErrorKind, recent[len(recent)-1].ErrorKind)
	}
	if MemoryBytes() <= 0 {
		t.Fatal("expected positive MemoryBytes")
	}
}

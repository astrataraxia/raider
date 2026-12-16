package live

import (
	"math/rand/v2"
	"testing"
	"time"
)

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

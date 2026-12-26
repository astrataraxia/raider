package model

import (
	"strconv"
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
	if st, ok := snap.FindByChannel(PlatformChzzk, "c1"); !ok || st.ViewerCount != 250 {
		t.Fatalf("FindByChannel failed: %+v %v", st, ok)
	}
	pop := snap.PopularTags(5)
	if len(pop) != 2 || pop[0] != "RPG" {
		t.Fatalf("PopularTags = %v", pop)
	}
}

func makeBenchSnapshot(n int) *Snapshot {
	now := time.Now().UTC()
	streams := make([]Stream, n)
	for i := range streams {
		p := PlatformChzzk
		if i%2 == 1 {
			p = PlatformSoop
		}
		id := strconv.Itoa(i)
		s, _ := NewStream(p, id, "ch-"+id, "Streamer"+id, "Playing RPG Game "+id, n-i, "", "https://chzzk.naver.com/live/ch-"+id, []string{"RPG", "Tag" + strconv.Itoa(i%50)}, now)
		streams[i] = s
	}
	return NewSnapshot(streams, now)
}

func BenchmarkSnapshotSearch(b *testing.B) {
	snap := makeBenchSnapshot(2000)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = snap.Search(nil, "rpg", "game 199")
	}
}

func BenchmarkPopularTags(b *testing.B) {
	snap := makeBenchSnapshot(2000)
	_ = snap.PopularTags(30)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = snap.PopularTags(30)
	}
}

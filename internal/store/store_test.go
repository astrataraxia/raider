package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/astrataraxia/raider/internal/collection"
	"github.com/astrataraxia/raider/internal/live"
)

func TestStoreSchemaAndFavoritesCatalog(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "raider.db")
	db, err := NewDB(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Initialize(ctx); err != nil {
		t.Fatal(err)
	}

	favs := NewFavoriteStore(db)
	if err := favs.Upsert(ctx, Favorite{
		Platform:     live.PlatformChzzk,
		ChannelID:    "c1",
		StreamerName: "Alpha",
	}); err != nil {
		t.Fatal(err)
	}
	if err := favs.Upsert(ctx, Favorite{
		Platform:     live.PlatformSoop,
		ChannelID:    "b2",
		StreamerName: "Beta",
	}); err != nil {
		t.Fatal(err)
	}
	if err := favs.UpdateCategory(ctx, live.PlatformChzzk, "c1", "게임"); err != nil {
		t.Fatal(err)
	}

	snaps := collection.NewSnapshotStore([]live.Platform{live.PlatformChzzk, live.PlatformSoop})
	now := time.Now().UTC()
	st1, _ := live.NewStream(live.PlatformChzzk, "l1", "c1", "Alpha", "Playing", 500, "", "https://chzzk.naver.com/live/c1", nil, now)
	snaps.ApplySuccess(live.PlatformChzzk, []live.Stream{st1}, now, nil)
	snaps.ApplySuccess(live.PlatformSoop, nil, now, nil)

	cat := NewFavoriteCatalog(favs, snaps, func() time.Time { return now })
	views, err := cat.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(views) != 2 {
		t.Fatalf("views len = %d, want 2", len(views))
	}
	if views[0].Status != "live" || views[0].Category != "게임" || views[0].ViewerCount == nil || *views[0].ViewerCount != 500 {
		t.Fatalf("unexpected first favorite view: %+v", views[0])
	}
	if views[1].Status != "offline" || views[1].ViewerCount != nil {
		t.Fatalf("unexpected second favorite view: %+v", views[1])
	}

	if err := favs.Delete(ctx, live.PlatformSoop, "b2"); err != nil {
		t.Fatal(err)
	}
	list, err := favs.List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("expected 1 favorite after delete, got %d (%v)", len(list), err)
	}
}

func TestLegacySchemaGuardAndChatCountsPruning(t *testing.T) {
	ctx := context.Background()
	legacyPath := filepath.Join(t.TempDir(), "legacy.db")
	conn, err := sql.Open("sqlite", legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.Exec(`CREATE TABLE chat_day_counts (channel_id TEXT, sender_channel_id TEXT, date_ymd INTEGER, count INTEGER);`)
	_ = conn.Close()
	if err != nil {
		t.Fatal(err)
	}

	legacyDB, _ := NewDB(legacyPath)
	if err := legacyDB.Initialize(ctx); err == nil {
		t.Fatal("expected legacy schema error")
	}

	// Valid chat counts + pruning
	dbPath := filepath.Join(t.TempDir(), "chat.db")
	db, _ := NewDB(dbPath)
	if err := db.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	cs := NewChatCountStore(db)
	if err := cs.RegisterTrackedViewer(ctx, "u1", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := cs.RecordBroadcastDays(ctx, []string{"c1"}, "2026-12-01"); err != nil {
		t.Fatal(err)
	}
	if err := cs.RecordBroadcastDays(ctx, []string{"c1"}, "2026-12-16"); err != nil {
		t.Fatal(err)
	}
	if err := cs.IncrementCounts(ctx, []ChatDelta{
		{ChannelID: "c1", SenderChannelID: "u1", DateYMD: 20261201, Delta: 3},
		{ChannelID: "c1", SenderChannelID: "u1", DateYMD: 20261216, Delta: 5},
	}); err != nil {
		t.Fatal(err)
	}
	if err := cs.PruneExpired(ctx, 20261210, "2026-12-10"); err != nil {
		t.Fatal(err)
	}
	counts, err := cs.QueryViewerCounts(ctx, "u1")
	if err != nil {
		t.Fatal(err)
	}
	if len(counts) != 1 || counts[0].DateYMD != 20261216 || counts[0].Count != 5 {
		t.Fatalf("unexpected counts after prune: %+v", counts)
	}
	days, err := cs.QueryBroadcastDays(ctx, "c1")
	if err != nil || len(days) != 1 || days[0] != "2026-12-16" {
		t.Fatalf("unexpected broadcast days after prune: %v (%v)", days, err)
	}
}

package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/astrataraxia/raider/internal/live"
)

func TestStoreSchemaAndFavoritesCatalog(t *testing.T) {
	ctx := context.Background()
	db, err := NewDB(filepath.Join(t.TempDir(), "raider.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Initialize(ctx); err != nil {
		t.Fatal(err)
	}

	if err := db.UpsertFavorite(ctx, Favorite{Platform: live.PlatformChzzk, ChannelID: "c1", StreamerName: "Alpha"}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertFavorite(ctx, Favorite{Platform: live.PlatformSoop, ChannelID: "b2", StreamerName: "Beta"}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateFavoriteCategory(ctx, live.PlatformChzzk, "c1", "게임"); err != nil {
		t.Fatal(err)
	}

	snaps := live.NewSnapshotStore(live.AllPlatforms)
	now := time.Now().UTC()
	st1, _ := live.NewStream(live.PlatformChzzk, "l1", "c1", "Alpha", "Playing", 500, "", "https://chzzk.naver.com/live/c1", nil, now)
	snaps.ApplySuccess(live.PlatformChzzk, []live.Stream{st1}, now, nil)
	snaps.ApplySuccess(live.PlatformSoop, nil, now, nil)

	views, err := db.ListFavoriteViews(ctx, snaps.Current(), now)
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

	if err := db.DeleteFavorite(ctx, live.PlatformSoop, "b2"); err != nil {
		t.Fatal(err)
	}
	list, err := db.ListFavorites(ctx)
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
	defer legacyDB.Close()
	if err := legacyDB.Initialize(ctx); err == nil {
		t.Fatal("expected legacy schema error")
	}

	db, _ := NewDB(filepath.Join(t.TempDir(), "chat.db"))
	defer db.Close()
	if err := db.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.RegisterTrackedViewer(ctx, "u1", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordBroadcastDays(ctx, []string{"c1"}, "2026-12-01"); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordBroadcastDays(ctx, []string{"c1"}, "2026-12-16"); err != nil {
		t.Fatal(err)
	}
	if err := db.IncrementChatCounts(ctx, []ChatDelta{
		{ChannelID: "c1", SenderChannelID: "u1", DateYMD: 20261201, Delta: 3},
		{ChannelID: "c1", SenderChannelID: "u1", DateYMD: 20261216, Delta: 5},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.PruneExpiredChat(ctx, 20261210, "2026-12-10"); err != nil {
		t.Fatal(err)
	}
	counts, err := db.QueryViewerCounts(ctx, "u1")
	if err != nil {
		t.Fatal(err)
	}
	if len(counts) != 1 || counts[0].DateYMD != 20261216 || counts[0].Count != 5 {
		t.Fatalf("unexpected counts after prune: %+v", counts)
	}
	days, err := db.QueryBroadcastDays(ctx, "c1")
	if err != nil || len(days) != 1 || days[0] != "2026-12-16" {
		t.Fatalf("unexpected broadcast days after prune: %v (%v)", days, err)
	}
}

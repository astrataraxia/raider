package repository

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/astrataraxia/raider/internal/model"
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

	if err := db.UpsertFavorite(ctx, model.Favorite{Platform: model.PlatformChzzk, ChannelID: "c1", StreamerName: "Alpha"}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertFavorite(ctx, model.Favorite{Platform: model.PlatformSoop, ChannelID: "b2", StreamerName: "Beta"}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateFavoriteCategory(ctx, model.PlatformChzzk, "c1", "게임"); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	st1, _ := model.NewStream(model.PlatformChzzk, "l1", "c1", "Alpha", "Playing", 500, "", "https://chzzk.naver.com/live/c1", nil, now)
	snap := &model.Snapshot{
		Streams: []model.Stream{st1},
		Platforms: map[model.Platform]model.PlatformState{
			model.PlatformChzzk: {Platform: model.PlatformChzzk, Streams: []model.Stream{st1}, SettledStreams: []model.Stream{st1}, LastSuccessAt: &now, LastAttemptAt: &now},
			model.PlatformSoop:  {Platform: model.PlatformSoop, LastSuccessAt: &now, LastAttemptAt: &now},
		},
		ObservedAt: now,
	}

	views, err := db.ListFavoriteViews(ctx, snap, now)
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

	if err := db.DeleteFavorite(ctx, model.PlatformSoop, "b2"); err != nil {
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
	if err := db.IncrementChatCounts(ctx, []model.ChatDelta{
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

func TestViewerFirstSeenRank(t *testing.T) {
	ctx := context.Background()
	db, err := NewDB(filepath.Join(t.TempDir(), "rank.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Initialize(ctx); err != nil {
		t.Fatal(err)
	}

	empty, err := db.QueryChannelViewerFirstSeenRank(ctx, "c1", "u1")
	if err != nil || empty.Found || empty.TotalSenders != 0 {
		t.Fatalf("empty rank = %+v, err=%v", empty, err)
	}

	if err := db.IncrementChatCounts(ctx, []model.ChatDelta{
		{ChannelID: "c1", SenderChannelID: "u_b", DateYMD: 20261210, Delta: 1},
		{ChannelID: "c1", SenderChannelID: "u_a", DateYMD: 20261210, Delta: 2},
		{ChannelID: "c1", SenderChannelID: "u_c", DateYMD: 20261212, Delta: 3},
	}); err != nil {
		t.Fatal(err)
	}
	// Repeat flush exercises the in-memory ID cache.
	if err := db.IncrementChatCounts(ctx, []model.ChatDelta{
		{ChannelID: "c1", SenderChannelID: "u_b", DateYMD: 20261215, Delta: 4},
	}); err != nil {
		t.Fatal(err)
	}

	rankB, err := db.QueryChannelViewerFirstSeenRank(ctx, "c1", "u_b")
	if err != nil || !rankB.Found || rankB.FirstSeenYMD != 20261210 || rankB.TotalSenders != 3 || rankB.EarlierCount != 1 {
		t.Fatalf("unexpected rank for u_b: %+v, err=%v", rankB, err)
	}
	rankMissing, err := db.QueryChannelViewerFirstSeenRank(ctx, "c1", "unknown")
	if err != nil || rankMissing.Found || rankMissing.TotalSenders != 3 {
		t.Fatalf("unexpected rank for missing sender: %+v, err=%v", rankMissing, err)
	}
}

func TestCategoryOpsAndNameSync(t *testing.T) {
	ctx := context.Background()
	db, err := NewDB(filepath.Join(t.TempDir(), "ops.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertFavorite(ctx, model.Favorite{Platform: model.PlatformChzzk, ChannelID: "c1", StreamerName: "OldName", Category: "게임"}); err != nil {
		t.Fatal(err)
	}
	changed, err := db.SyncFavoriteNames(ctx, map[model.ChannelKey]string{{Platform: model.PlatformChzzk, ChannelID: "c1"}: "NewName"})
	if err != nil || changed != 1 {
		t.Fatalf("SyncFavoriteNames = %d, %v, want 1", changed, err)
	}
	changed2, err := db.SyncFavoriteNames(ctx, map[model.ChannelKey]string{{Platform: model.PlatformChzzk, ChannelID: "c1"}: "NewName"})
	if err != nil || changed2 != 0 {
		t.Fatalf("SyncFavoriteNames repeat = %d, %v, want 0", changed2, err)
	}
	if err := db.RenameFavoriteCategory(ctx, "게임", "RPG"); err != nil {
		t.Fatal(err)
	}
	if err := db.RenameFavoriteCategory(ctx, "기본", "기타"); err == nil {
		t.Fatal("expected rename of default category to fail")
	}
	list, _ := db.ListFavorites(ctx)
	if len(list) != 1 || list[0].StreamerName != "NewName" || list[0].Category != "RPG" {
		t.Fatalf("unexpected favorite after sync+rename: %+v", list)
	}
	if err := db.DeleteFavoriteCategory(ctx, "RPG"); err != nil {
		t.Fatal(err)
	}
	list, _ = db.ListFavorites(ctx)
	if list[0].Category != "기본" {
		t.Fatalf("category after delete = %q, want 기본", list[0].Category)
	}
}

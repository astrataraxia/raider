package service

import (
	"context"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/astrataraxia/raider/internal/config"
	"github.com/astrataraxia/raider/internal/model"
	"github.com/astrataraxia/raider/internal/repository"
)

func TestChatFrameAndServerNumber(t *testing.T) {
	if n := ServerNumber("chat-1"); n < 1 || n > 9 {
		t.Fatalf("unexpected server number: %d", n)
	}

	frame := `{"cmd":93101,"bdy":[{"uid":"u1","msgTime":1700000000,"msg":"hello"},{"uid":"anonymous","profile":"{\"userIdHash\":\"u2\"}","msgTime":1700000001},{"uid":"anonymous","msgTime":1700000002}]}`
	cmd, senders, err := ParseChatFrame([]byte(frame))
	if err != nil {
		t.Fatal(err)
	}
	if cmd != cmdChat || len(senders) != 2 {
		t.Fatalf("cmd=%d senders=%+v", cmd, senders)
	}
	if senders[0].SenderChannelID != "u1" || senders[1].SenderChannelID != "u2" {
		t.Fatalf("unexpected senders: %+v", senders)
	}
}

func TestOAuthStateStore(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	st := NewOAuthStateStore(func() time.Time { return now })
	tok, err := st.Issue()
	if err != nil || tok == "" {
		t.Fatalf("Issue() = %q, %v", tok, err)
	}
	if !st.Consume(tok) {
		t.Fatal("expected Consume to succeed once")
	}
	if st.Consume(tok) {
		t.Fatal("expected replay Consume to fail")
	}

	tok2, _ := st.Issue()
	now = now.Add(11 * time.Minute)
	if st.Consume(tok2) {
		t.Fatal("expected expired state to fail")
	}
}

func TestBuildViewerRecap(t *testing.T) {
	days := []model.ViewerDayCount{
		{ChannelID: "c1", DateYMD: 20261214, Count: 10},
		{ChannelID: "c1", DateYMD: 20261216, Count: 5},
		{ChannelID: "c2", DateYMD: 20261215, Count: 2},
		{ChannelID: "c3", DateYMD: 20261215, Count: 1},
	}
	bDays := []string{"2026-12-14", "2026-12-15", "2026-12-16"}
	firstSeen := []model.SenderFirstSeen{
		{SenderChannelID: "me", FirstSeenYMD: 20261214},
		{SenderChannelID: "other", FirstSeenYMD: 20261215},
	}
	names := map[string]string{"c1": "HomeStreamer"}

	if home := FindHomeChannelID(days); home != "c1" {
		t.Fatalf("FindHomeChannelID() = %q, want c1", home)
	}

	r := BuildViewerRecap("me", days, bDays, firstSeen, names)
	if r.HomeChannelID != "c1" || r.HomeChannelName != "HomeStreamer" {
		t.Fatalf("unexpected home: %+v", r)
	}
	if !r.HasAttendanceBadge || !r.HasLoyaltyBadge || !r.HasHopperBadge || !r.HasVeteranBadge {
		t.Fatalf("expected all 4 badges, got %+v", r)
	}
	if r.LongestStreak != 1 || r.CurrentStreak != 1 {
		t.Fatalf("unexpected streaks: longest=%d current=%d", r.LongestStreak, r.CurrentStreak)
	}
}

func TestChatWorkerPruneRetriesAfterError(t *testing.T) {
	db, err := repository.NewDB(filepath.Join(t.TempDir(), "chat.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	w := NewChatWorker(config.ChatOptions{Enabled: true, RetentionDays: 7}, db, NewSnapshotStore(model.AllPlatforms), nil, nil, func() time.Time { return now })

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	w.pruneIfDue(canceledCtx)
	if w.lastPrunedKST != "" {
		t.Fatalf("lastPrunedKST set despite failed prune: %q", w.lastPrunedKST)
	}

	w.pruneIfDue(context.Background())
	if w.lastPrunedKST == "" {
		t.Fatal("expected lastPrunedKST to be set after successful prune")
	}
}

func TestChatMessageYMD(t *testing.T) {
	// 2026-12-26 15:01 UTC == 2026-12-27 00:01 KST; msgTime is 2 minutes earlier -> 2026-12-26 KST.
	fallback := time.Date(2026, 12, 26, 15, 1, 0, 0, time.UTC)
	msgTs := time.Date(2026, 12, 26, 14, 59, 0, 0, time.UTC).UnixMilli()
	if got := chatMessageYMD(msgTs, fallback); got != 20261226 {
		t.Fatalf("chatMessageYMD(valid) = %d, want 20261226", got)
	}
	// Seconds-only / out-of-range value falls back to server clock.
	if got := chatMessageYMD(1700000000, fallback); got != 20261227 {
		t.Fatalf("chatMessageYMD(fallback) = %d, want 20261227", got)
	}
}

func BenchmarkBuildViewerRecap(b *testing.B) {
	days := make([]model.ViewerDayCount, 200)
	bDays := make([]string, 100)
	for i := range days {
		days[i] = model.ViewerDayCount{ChannelID: "c" + strconv.Itoa(i%5), DateYMD: 20260101 + (i % 28), Count: int64(i + 1)}
	}
	for i := range bDays {
		bDays[i] = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, i).Format("2006-01-02")
	}
	firstSeen := make([]model.SenderFirstSeen, 5000)
	for i := range firstSeen {
		firstSeen[i] = model.SenderFirstSeen{SenderChannelID: "u" + strconv.Itoa(i), FirstSeenYMD: 20260101 + (i % 28)}
	}
	names := map[string]string{"c0": "Home"}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = BuildViewerRecap("u0", days, bDays, firstSeen, names)
	}
}

func BenchmarkParseChatFrame(b *testing.B) {
	frame := []byte(`{"cmd":93101,"bdy":[{"uid":"u1","msgTime":1700000000,"msg":"hello"},{"uid":"anonymous","profile":"{\"userIdHash\":\"u2\"}","msgTime":1700000001}]}`)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, _, _ = ParseChatFrame(frame)
	}
}

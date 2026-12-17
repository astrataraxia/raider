package service

import (
	"testing"
	"time"

	"github.com/astrataraxia/raider/internal/model"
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

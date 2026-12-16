package recap

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/astrataraxia/raider/internal/config"
	"github.com/astrataraxia/raider/internal/live"
	"github.com/astrataraxia/raider/internal/store"
	"github.com/coder/websocket"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	cmdPing, cmdPong, cmdChat = 0, 10000, 93101
	OAuthStateTTL             = 10 * time.Minute
)

var seoulLoc = time.FixedZone("KST", 9*60*60)

func SeoulLocation() *time.Location { return seoulLoc }
func DateKST(t time.Time) string    { return t.In(seoulLoc).Format("2006-01-02") }
func DateYMD(t time.Time) int {
	k := t.In(seoulLoc)
	return k.Year()*10000 + int(k.Month())*100 + k.Day()
}
func ParseYMD(ymd int) (time.Time, bool) {
	y, m, d := ymd/10000, (ymd/100)%100, ymd%100
	if ymd < 10000101 || ymd > 99991231 || m < 1 || m > 12 || d < 1 || d > 31 {
		return time.Time{}, false
	}
	return time.Date(y, time.Month(m), d, 0, 0, 0, 0, seoulLoc), true
}

type OAuthStateStore struct {
	mu      sync.Mutex
	entries map[string]time.Time
	now     func() time.Time
}

func NewOAuthStateStore(now func() time.Time) *OAuthStateStore {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &OAuthStateStore{entries: map[string]time.Time{}, now: now}
}
func (s *OAuthStateStore) Issue() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	state, now := base64.RawURLEncoding.EncodeToString(buf), s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, exp := range s.entries {
		if now.After(exp) {
			delete(s.entries, k)
		}
	}
	s.entries[state] = now.Add(OAuthStateTTL)
	return state, nil
}
func (s *OAuthStateStore) Consume(state string) bool {
	if state == "" {
		return false
	}
	s.mu.Lock()
	exp, ok := s.entries[state]
	delete(s.entries, state)
	s.mu.Unlock()
	return ok && !s.now().After(exp)
}

type RecapChannel struct {
	ChannelID, Name string
	Count           int64
}
type RecapMonth struct {
	Month string
	Count int64
}
type ViewerRecap struct {
	HomeChannelID, HomeChannelName, HomeFirstSeen                        string
	HomeShare, AttendanceRate                                            float64
	TotalChats                                                           int64
	ActiveChannels, ActiveDays, LongestStreak, CurrentStreak             int
	HasAttendanceBadge, HasLoyaltyBadge, HasHopperBadge, HasVeteranBadge bool
	Channels                                                             []RecapChannel
	Months                                                               []RecapMonth
	RecentHomeDays                                                       []bool
}

func BuildViewerRecap(viewerID string, viewerDays []store.ViewerDayCount, homeBroadcastDays []string, homeFirstSeen []store.SenderFirstSeen, names map[string]string) ViewerRecap {
	if len(viewerDays) == 0 {
		return ViewerRecap{}
	}
	totals, months, dates := map[string]int64{}, map[string]int64{}, map[int]struct{}{}
	var total int64
	for _, r := range viewerDays {
		totals[r.ChannelID] += r.Count
		dates[r.DateYMD] = struct{}{}
		if t, ok := ParseYMD(r.DateYMD); ok {
			months[t.Format("2006-01")] += r.Count
		}
		total += r.Count
	}
	channels := make([]RecapChannel, 0, len(totals))
	for cid, cnt := range totals {
		channels = append(channels, RecapChannel{cid, cmp.Or(names[cid], cid), cnt})
	}
	slices.SortFunc(channels, func(a, b RecapChannel) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.ChannelID, b.ChannelID))
	})
	home, chattedHome := channels[0], map[string]struct{}{}
	for _, r := range viewerDays {
		if t, ok := ParseYMD(r.DateYMD); r.ChannelID == home.ChannelID && ok {
			chattedHome[t.Format("2006-01-02")] = struct{}{}
		}
	}
	orderedDays := slices.Clone(homeBroadcastDays)
	slices.Sort(orderedDays)
	attended, longest, run := 0, 0, 0
	for _, d := range orderedDays {
		if _, ok := chattedHome[d]; ok {
			attended++
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	var homeShare, attendanceRate float64
	if total > 0 {
		homeShare = float64(home.Count) / float64(total)
	}
	if len(orderedDays) > 0 {
		attendanceRate = float64(attended) / float64(len(orderedDays))
	}
	recent := make([]bool, 0, min(len(orderedDays), 7))
	for _, d := range orderedDays[max(0, len(orderedDays)-7):] {
		_, ok := chattedHome[d]
		recent = append(recent, ok)
	}
	firstSeenStr := ""
	if i := slices.IndexFunc(homeFirstSeen, func(fs store.SenderFirstSeen) bool { return fs.SenderChannelID == viewerID }); i >= 0 {
		if t, ok := ParseYMD(homeFirstSeen[i].FirstSeenYMD); ok {
			firstSeenStr = t.Format("2006-01-02")
		}
	}
	monthRows := make([]RecapMonth, 0, len(months))
	for m, cnt := range months {
		monthRows = append(monthRows, RecapMonth{m, cnt})
	}
	slices.SortFunc(monthRows, func(a, b RecapMonth) int { return cmp.Compare(a.Month, b.Month) })
	veteran := false
	if len(homeFirstSeen) > 0 {
		ord := slices.Clone(homeFirstSeen)
		slices.SortFunc(ord, func(a, b store.SenderFirstSeen) int {
			return cmp.Or(cmp.Compare(a.FirstSeenYMD, b.FirstSeenYMD), cmp.Compare(a.SenderChannelID, b.SenderChannelID))
		})
		veteran = slices.ContainsFunc(ord[:max(1, int(math.Ceil(float64(len(ord))*0.1)))], func(fs store.SenderFirstSeen) bool { return fs.SenderChannelID == viewerID })
	}
	return ViewerRecap{
		home.ChannelID, home.Name, firstSeenStr, homeShare, attendanceRate, total, len(totals), len(dates), longest, run,
		attendanceRate >= 0.5 && len(orderedDays) > 0, homeShare >= 0.5, len(totals) >= 3, veteran, channels, monthRows, recent,
	}
}

type ChatSender struct {
	SenderChannelID string
	MessageTimeMs   int64
}

func ServerNumber(id string) int {
	sum := 0
	for _, r := range id {
		sum += int(r)
	}
	if sum < 0 {
		sum = -sum
	}
	return (sum % 9) + 1
}
func ParseChatFrame(raw []byte) (int, []ChatSender, error) {
	if len(raw) == 0 {
		return -1, nil, nil
	}
	var root struct {
		Cmd int             `json:"cmd"`
		Bdy json.RawMessage `json:"bdy"`
	}
	if err := json.Unmarshal(raw, &root); err != nil || root.Cmd != cmdChat || len(root.Bdy) == 0 {
		if err != nil {
			return -1, nil, err
		}
		return root.Cmd, nil, nil
	}
	var items []json.RawMessage
	if t := strings.TrimSpace(string(root.Bdy)); strings.HasPrefix(t, "[") {
		if err := json.Unmarshal(root.Bdy, &items); err != nil {
			return root.Cmd, nil, err
		}
	} else if strings.HasPrefix(t, "{") {
		items = []json.RawMessage{root.Bdy}
	}
	var senders []ChatSender
	for _, rawItem := range items {
		var it struct {
			UID     string          `json:"uid"`
			Profile json.RawMessage `json:"profile"`
			MsgTime *int64          `json:"msgTime"`
		}
		if json.Unmarshal(rawItem, &it) != nil || it.MsgTime == nil {
			continue
		}
		id := strings.TrimSpace(it.UID)
		if id == "" || strings.EqualFold(id, "anonymous") {
			id = profileUserID(it.Profile)
		}
		if id != "" && !strings.EqualFold(id, "anonymous") {
			senders = append(senders, ChatSender{id, *it.MsgTime})
		}
	}
	return root.Cmd, senders, nil
}
func profileUserID(raw json.RawMessage) string {
	data := []byte(strings.TrimSpace(string(raw)))
	if len(data) > 0 && data[0] == '"' {
		var s string
		if json.Unmarshal(data, &s) == nil {
			data = []byte(s)
		}
	}
	var n struct {
		UserIDHash string `json:"userIdHash"`
	}
	_ = json.Unmarshal(data, &n)
	return strings.TrimSpace(n.UserIDHash)
}

type chatKey struct {
	ch, sender string
	ymd        int
}
type ChatWorker struct {
	options                  config.ChatOptions
	db                       *store.DB
	snapshots                *live.SnapshotStore
	hc                       *http.Client
	statusLog                *live.StatusLog
	now                      func() time.Time
	mu                       sync.Mutex
	pending                  map[chatKey]int64
	sockets                  map[string]context.CancelFunc
	lastPrunedKST, lastError string
	trackedSet, allowedSet   map[string]struct{}
}

func NewChatWorker(opts config.ChatOptions, db *store.DB, snaps *live.SnapshotStore, hc *http.Client, log *live.StatusLog, now func() time.Time) *ChatWorker {
	if hc == nil {
		hc = &http.Client{}
	}
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	allowed := make(map[string]struct{}, len(opts.AllowedSenderIDs))
	for _, id := range opts.AllowedSenderIDs {
		allowed[id] = struct{}{}
	}
	return &ChatWorker{
		options: opts, db: db, snapshots: snaps, hc: hc, statusLog: log, now: now,
		pending: map[chatKey]int64{}, sockets: map[string]context.CancelFunc{}, trackedSet: map[string]struct{}{}, allowedSet: allowed,
	}
}
func (w *ChatWorker) Enabled() bool          { return w.options.Enabled }
func (w *ChatWorker) ActiveSocketCount() int { w.mu.Lock(); defer w.mu.Unlock(); return len(w.sockets) }
func (w *ChatWorker) LastError() string      { w.mu.Lock(); defer w.mu.Unlock(); return w.lastError }
func (w *ChatWorker) Run(ctx context.Context) {
	if !w.options.Enabled {
		return
	}
	var wg sync.WaitGroup
	defer func() {
		w.mu.Lock()
		for ch, cancel := range w.sockets {
			cancel()
			delete(w.sockets, ch)
		}
		w.mu.Unlock()
		wg.Wait()
		_ = w.flushPending(context.Background())
	}()
	for {
		if tracked, err := w.db.ListTrackedViewers(ctx); err == nil {
			w.mu.Lock()
			w.trackedSet = tracked
			w.mu.Unlock()
		}
		liveChzzk := w.liveFavChzzk(ctx)
		if len(liveChzzk) > 0 {
			_ = w.db.RecordBroadcastDays(ctx, liveChzzk, DateKST(w.now()))
		}
		w.syncSockets(ctx, &wg, liveChzzk)
		if !live.Sleep(ctx, 15*time.Second) {
			return
		}
		_ = w.flushPending(ctx)
		w.pruneIfDue(ctx)
	}
}
func (w *ChatWorker) pruneIfDue(ctx context.Context) {
	if w.options.RetentionDays <= 0 {
		return
	}
	today := DateKST(w.now())
	w.mu.Lock()
	already := w.lastPrunedKST == today
	w.lastPrunedKST = today
	w.mu.Unlock()
	if !already {
		cutoff := w.now().In(seoulLoc).AddDate(0, 0, -w.options.RetentionDays)
		_ = w.db.PruneExpiredChat(ctx, DateYMD(cutoff), DateKST(cutoff))
	}
}
func (w *ChatWorker) liveFavChzzk(ctx context.Context) []string {
	favs, err := w.db.ListFavorites(ctx)
	if err != nil {
		return nil
	}
	favSet, seen := map[string]struct{}{}, map[string]struct{}{}
	for _, f := range favs {
		if f.Platform == live.PlatformChzzk {
			favSet[f.ChannelID] = struct{}{}
		}
	}
	var out []string
	for _, st := range w.snapshots.Current().Streams {
		if _, ok := favSet[st.ChannelID]; st.Platform == live.PlatformChzzk && ok {
			if _, dup := seen[st.ChannelID]; !dup {
				seen[st.ChannelID] = struct{}{}
				out = append(out, st.ChannelID)
			}
		}
	}
	return out
}
func (w *ChatWorker) syncSockets(parentCtx context.Context, wg *sync.WaitGroup, liveChannels []string) {
	desired := make(map[string]struct{}, len(liveChannels))
	for _, ch := range liveChannels {
		desired[ch] = struct{}{}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for ch, cancel := range w.sockets {
		if _, ok := desired[ch]; !ok {
			cancel()
			delete(w.sockets, ch)
		}
	}
	for ch := range desired {
		if _, ok := w.sockets[ch]; ok {
			continue
		}
		sockCtx, cancel := context.WithCancel(parentCtx)
		w.sockets[ch] = cancel
		cid := ch
		wg.Go(func() { w.runSocketLoop(sockCtx, cid) })
	}
}
func (w *ChatWorker) openChatAccess(ctx context.Context, channelID string) (string, string) {
	get := func(u string, dst any) bool {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return false
		}
		req.Header.Set("User-Agent", "Raider/0.1")
		resp, err := w.hc.Do(req)
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		return resp.StatusCode >= 200 && resp.StatusCode < 300 && json.NewDecoder(resp.Body).Decode(dst) == nil
	}
	var st struct {
		Content *struct{ Status, ChatChannelID string }
	}
	if !get("https://api.chzzk.naver.com/polling/v2/channels/"+url.PathEscape(channelID)+"/live-status", &st) || st.Content == nil || !strings.EqualFold(st.Content.Status, "OPEN") {
		return "", ""
	}
	chatCID := strings.TrimSpace(st.Content.ChatChannelID)
	var tok struct{ Content *struct{ AccessToken string } }
	if chatCID == "" || !get("https://comm-api.game.naver.com/nng_main/v1/chats/access-token?channelId="+url.QueryEscape(chatCID)+"&chatType=STREAMING", &tok) || tok.Content == nil {
		return "", ""
	}
	return chatCID, strings.TrimSpace(tok.Content.AccessToken)
}
func (w *ChatWorker) runSocketLoop(ctx context.Context, channelID string) {
	for ctx.Err() == nil {
		chatCID, token := w.openChatAccess(ctx, channelID)
		if chatCID == "" || token == "" {
			if !live.Sleep(ctx, 20*time.Second) {
				return
			}
			continue
		}
		if err := w.connectAndRead(ctx, channelID, chatCID, token); err != nil && ctx.Err() == nil {
			w.mu.Lock()
			w.lastError = err.Error()
			w.mu.Unlock()
			if w.statusLog != nil {
				w.statusLog.Add(w.now(), "CHZZK", "chat", "Socket")
			}
			slog.Debug("CHZZK chat socket disconnected", "channelId", channelID, "err", err)
		}
		if !live.Sleep(ctx, 5*time.Second) {
			return
		}
	}
}
func (w *ChatWorker) connectAndRead(ctx context.Context, channelID, chatCID, token string) error {
	conn, _, err := websocket.Dial(ctx, fmt.Sprintf("wss://kr-ss%d.chat.naver.com/chat", ServerNumber(chatCID)), nil)
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	payload, _ := json.Marshal(map[string]any{"ver": "2", "cmd": 100, "svcid": "game", "cid": chatCID, "tid": 1, "bdy": map[string]any{"accTkn": token, "auth": "READ", "devType": 2001}})
	if err := conn.Write(ctx, websocket.MessageText, payload); err != nil {
		return err
	}
	pong, _ := json.Marshal(map[string]any{"cmd": cmdPong, "ver": "2"})
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		cmd, senders, err := ParseChatFrame(data)
		if err != nil {
			continue
		}
		if cmd == cmdPing {
			if err := conn.Write(ctx, websocket.MessageText, pong); err != nil {
				return err
			}
		} else if cmd == cmdChat && len(senders) > 0 {
			w.recordSenders(channelID, senders)
		}
	}
}
func (w *ChatWorker) recordSenders(channelID string, senders []ChatSender) {
	ymd := DateYMD(w.now())
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, s := range senders {
		_, ok1 := w.allowedSet[s.SenderChannelID]
		_, ok2 := w.trackedSet[s.SenderChannelID]
		if ok1 || ok2 {
			w.pending[chatKey{channelID, s.SenderChannelID, ymd}]++
		}
	}
}
func (w *ChatWorker) flushPending(ctx context.Context) error {
	w.mu.Lock()
	if len(w.pending) == 0 {
		w.mu.Unlock()
		return nil
	}
	snap := w.pending
	w.pending = map[chatKey]int64{}
	w.mu.Unlock()
	deltas := make([]store.ChatDelta, 0, len(snap))
	for k, delta := range snap {
		deltas = append(deltas, store.ChatDelta{ChannelID: k.ch, SenderChannelID: k.sender, DateYMD: k.ymd, Delta: delta})
	}
	if err := w.db.IncrementChatCounts(ctx, deltas); err != nil {
		w.mu.Lock()
		for k, delta := range snap {
			w.pending[k] += delta
		}
		w.mu.Unlock()
		return err
	}
	return nil
}

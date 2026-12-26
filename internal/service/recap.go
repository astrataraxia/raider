package service

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	mathrand "math/rand/v2"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/astrataraxia/raider/internal/config"
	"github.com/astrataraxia/raider/internal/model"
	"github.com/astrataraxia/raider/internal/repository"
	"github.com/astrataraxia/raider/pkg/util"
	"github.com/coder/websocket"
)

const (
	cmdPing, cmdPong, cmdChat = 0, 10000, 93101
	OAuthStateTTL             = 10 * time.Minute
	maxOAuthStates            = 4096
	chatReadTimeout           = 2 * time.Minute
	chatMinBackoff            = 5 * time.Second
	chatMaxBackoff            = 60 * time.Second
	chatStableConnDuration    = 30 * time.Second
	minValidMsgTimeMs         = 1_000_000_000_000 // 2001-09-09 UTC
	maxValidMsgTimeMs         = 4_102_444_800_000 // 2100-01-01 UTC
)

var pongPayload = []byte(`{"cmd":10000,"ver":"2"}`)

type OAuthStateStore struct {
	mu      sync.Mutex
	entries map[string]time.Time
	now     func() time.Time
}

func NewOAuthStateStore(now func() time.Time) *OAuthStateStore {
	return &OAuthStateStore{entries: map[string]time.Time{}, now: util.DefaultNow(now)}
}

func (s *OAuthStateStore) evictLocked(now time.Time) {
	if len(s.entries) >= maxOAuthStates/2 {
		for k, exp := range s.entries {
			if now.After(exp) {
				delete(s.entries, k)
			}
		}
	}
	if len(s.entries) < maxOAuthStates {
		return
	}
	var oldestKey string
	var oldestExp time.Time
	for k, exp := range s.entries {
		if oldestKey == "" || exp.Before(oldestExp) {
			oldestKey, oldestExp = k, exp
		}
	}
	if oldestKey != "" {
		delete(s.entries, oldestKey)
	}
}

func (s *OAuthStateStore) Issue() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	state, now := base64.RawURLEncoding.EncodeToString(buf), s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.evictLocked(now)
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

func FindHomeChannelID(viewerDays []model.ViewerDayCount) string {
	if len(viewerDays) == 0 {
		return ""
	}
	totals := make(map[string]int64, 16)
	for _, r := range viewerDays {
		totals[r.ChannelID] += r.Count
	}
	bestID, bestCnt := "", int64(-1)
	for cid, cnt := range totals {
		if cnt > bestCnt || (cnt == bestCnt && (bestID == "" || cid < bestID)) {
			bestID, bestCnt = cid, cnt
		}
	}
	return bestID
}

func computeFirstSeenRank(viewerID string, homeFirstSeen []model.SenderFirstSeen) model.ViewerFirstSeenRank {
	rank := model.ViewerFirstSeenRank{TotalSenders: len(homeFirstSeen)}
	for _, fs := range homeFirstSeen {
		if fs.SenderChannelID == viewerID {
			if !rank.Found || fs.FirstSeenYMD < rank.FirstSeenYMD {
				rank.FirstSeenYMD = fs.FirstSeenYMD
				rank.Found = true
			}
		}
	}
	if !rank.Found {
		return rank
	}
	for _, fs := range homeFirstSeen {
		if fs.FirstSeenYMD < rank.FirstSeenYMD || (fs.FirstSeenYMD == rank.FirstSeenYMD && fs.SenderChannelID < viewerID) {
			rank.EarlierCount++
		}
	}
	return rank
}

func parseDateKSTToYMD(s string) (int, bool) {
	if len(s) != 10 || s[4] != '-' || s[7] != '-' {
		return 0, false
	}
	d := func(i int) (int, bool) {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		return int(c - '0'), true
	}
	var vals [8]int
	for idx, pos := range [8]int{0, 1, 2, 3, 5, 6, 8, 9} {
		v, ok := d(pos)
		if !ok {
			return 0, false
		}
		vals[idx] = v
	}
	y := vals[0]*1000 + vals[1]*100 + vals[2]*10 + vals[3]
	m := vals[4]*10 + vals[5]
	day := vals[6]*10 + vals[7]
	return y*10000 + m*100 + day, true
}

func BuildViewerRecap(viewerID string, viewerDays []model.ViewerDayCount, homeBroadcastDays []string, homeFirstSeen []model.SenderFirstSeen, names map[string]string) model.ViewerRecap {
	return BuildViewerRecapWithRank(viewerDays, homeBroadcastDays, computeFirstSeenRank(viewerID, homeFirstSeen), names)
}

func computeHomeStreaks(orderedDays []string, chattedHome map[int]struct{}) (attended, longest, current int, recent []bool) {
	for _, d := range orderedDays {
		if ymd, ok := parseDateKSTToYMD(d); ok {
			if _, hit := chattedHome[ymd]; hit {
				attended++
				current++
				longest = max(longest, current)
				continue
			}
		}
		current = 0
	}
	recent = make([]bool, 0, min(len(orderedDays), 7))
	for _, d := range orderedDays[max(0, len(orderedDays)-7):] {
		ymd, ok := parseDateKSTToYMD(d)
		_, hit := chattedHome[ymd]
		recent = append(recent, ok && hit)
	}
	return attended, longest, current, recent
}

func buildMonthRows(months map[int]int64) []model.RecapMonth {
	keys := make([]int, 0, len(months))
	for ym := range months {
		keys = append(keys, ym)
	}
	slices.Sort(keys)
	rows := make([]model.RecapMonth, len(keys))
	for i, ym := range keys {
		rows[i] = model.RecapMonth{Month: fmt.Sprintf("%04d-%02d", ym/100, ym%100), Count: months[ym]}
	}
	return rows
}

func BuildViewerRecapWithRank(viewerDays []model.ViewerDayCount, homeBroadcastDays []string, rank model.ViewerFirstSeenRank, names map[string]string) model.ViewerRecap {
	if len(viewerDays) == 0 {
		return model.ViewerRecap{}
	}
	totals := make(map[string]int64, 16)
	months := make(map[int]int64, 12)
	dates := make(map[int]struct{}, len(viewerDays))
	validDates := make(map[int]struct{}, len(viewerDays))
	var total int64
	for _, r := range viewerDays {
		totals[r.ChannelID] += r.Count
		dates[r.DateYMD] = struct{}{}
		if _, ok := util.ParseYMD(r.DateYMD); ok {
			validDates[r.DateYMD] = struct{}{}
			months[r.DateYMD/100] += r.Count
		}
		total += r.Count
	}
	channels := make([]model.RecapChannel, 0, len(totals))
	for cid, cnt := range totals {
		channels = append(channels, model.RecapChannel{ChannelID: cid, Name: cmp.Or(names[cid], cid), Count: cnt})
	}
	slices.SortFunc(channels, func(a, b model.RecapChannel) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.ChannelID, b.ChannelID))
	})
	home := channels[0]
	chattedHome := make(map[int]struct{}, len(validDates))
	for _, r := range viewerDays {
		if _, ok := validDates[r.DateYMD]; ok && r.ChannelID == home.ChannelID {
			chattedHome[r.DateYMD] = struct{}{}
		}
	}
	orderedDays := homeBroadcastDays
	if !slices.IsSorted(orderedDays) {
		orderedDays = slices.Clone(homeBroadcastDays)
		slices.Sort(orderedDays)
	}
	attended, longest, run, recent := computeHomeStreaks(orderedDays, chattedHome)
	var homeShare, attendanceRate float64
	if total > 0 {
		homeShare = float64(home.Count) / float64(total)
	}
	if len(orderedDays) > 0 {
		attendanceRate = float64(attended) / float64(len(orderedDays))
	}
	firstSeenStr := ""
	if rank.Found {
		if t, ok := util.ParseYMD(rank.FirstSeenYMD); ok {
			firstSeenStr = t.Format("2006-01-02")
		}
	}
	veteran := rank.Found && rank.TotalSenders > 0 && rank.EarlierCount < max(1, int(math.Ceil(float64(rank.TotalSenders)*0.1)))
	return model.ViewerRecap{
		HomeChannelID: home.ChannelID, HomeChannelName: home.Name, HomeFirstSeen: firstSeenStr,
		HomeShare: homeShare, AttendanceRate: attendanceRate, TotalChats: total,
		ActiveChannels: len(totals), ActiveDays: len(dates), LongestStreak: longest, CurrentStreak: run,
		HasAttendanceBadge: attendanceRate >= 0.5 && len(orderedDays) > 0, HasLoyaltyBadge: homeShare >= 0.5,
		HasHopperBadge: len(totals) >= 3, HasVeteranBadge: veteran,
		Channels: channels, Months: buildMonthRows(months), RecentHomeDays: recent,
	}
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

func ParseChatFrame(raw []byte) (int, []model.ChatSender, error) {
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
	trimmed := bytes.TrimSpace(root.Bdy)
	if len(trimmed) == 0 {
		return root.Cmd, nil, nil
	}
	var items []json.RawMessage
	switch trimmed[0] {
	case '[':
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return root.Cmd, nil, err
		}
	case '{':
		items = []json.RawMessage{trimmed}
	default:
		return root.Cmd, nil, nil
	}
	senders := make([]model.ChatSender, 0, len(items))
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
			senders = append(senders, model.ChatSender{SenderChannelID: id, MessageTimeMs: *it.MsgTime})
		}
	}
	return root.Cmd, senders, nil
}

func profileUserID(raw json.RawMessage) string {
	data := bytes.TrimSpace(raw)
	if len(data) == 0 {
		return ""
	}
	if data[0] == '"' {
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
	db                       *repository.DB
	snapshots                *SnapshotStore
	hc                       *http.Client
	statusLog                *StatusLog
	now                      func() time.Time
	mu                       sync.Mutex
	pending                  map[chatKey]int64
	sockets                  map[string]context.CancelFunc
	lastPrunedKST, lastError string
	lastFlushAt              time.Time
	trackedSet, allowedSet   map[string]struct{}
	recordedDateKST          string
	recordedBroadcastChs     map[string]struct{}
}

func NewChatWorker(opts config.ChatOptions, db *repository.DB, snaps *SnapshotStore, hc *http.Client, log *StatusLog, now func() time.Time) *ChatWorker {
	if hc == nil {
		hc = &http.Client{}
	}
	allowed := make(map[string]struct{}, len(opts.AllowedSenderIDs))
	for _, id := range opts.AllowedSenderIDs {
		allowed[id] = struct{}{}
	}
	return &ChatWorker{
		options: opts, db: db, snapshots: snaps, hc: hc, statusLog: log, now: util.DefaultNow(now),
		pending: map[chatKey]int64{}, sockets: map[string]context.CancelFunc{},
		trackedSet: map[string]struct{}{}, allowedSet: allowed, recordedBroadcastChs: map[string]struct{}{},
	}
}

type ChatStats struct {
	ActiveSockets int
	PendingCount  int
	LastError     string
	LastFlushAt   time.Time
}

func (w *ChatWorker) Enabled() bool { return w.options.Enabled }

func (w *ChatWorker) Stats() ChatStats {
	w.mu.Lock()
	defer w.mu.Unlock()
	return ChatStats{
		ActiveSockets: len(w.sockets),
		PendingCount:  len(w.pending),
		LastError:     w.lastError,
		LastFlushAt:   w.lastFlushAt,
	}
}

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
		flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = w.flushPending(flushCtx)
	}()
	for {
		if tracked, err := w.db.ListTrackedViewers(ctx); err == nil {
			w.mu.Lock()
			w.trackedSet = tracked
			w.mu.Unlock()
		}
		if liveChzzk, err := w.liveFavChzzk(ctx); err == nil {
			w.recordNewBroadcastDays(ctx, liveChzzk)
			w.syncSockets(ctx, &wg, liveChzzk)
		} else {
			slog.Warn("CHZZK chat worker skipped socket sync due to favorites query error", "err", err)
		}
		if !util.Sleep(ctx, 15*time.Second) {
			return
		}
		_ = w.flushPending(ctx)
		w.pruneIfDue(ctx)
	}
}

func (w *ChatWorker) recordNewBroadcastDays(ctx context.Context, liveChzzk []string) {
	if len(liveChzzk) == 0 {
		return
	}
	today := util.DateKST(w.now())
	if w.recordedDateKST != today {
		w.recordedDateKST = today
		clear(w.recordedBroadcastChs)
	}
	var unrecorded []string
	for _, cid := range liveChzzk {
		if _, done := w.recordedBroadcastChs[cid]; !done {
			unrecorded = append(unrecorded, cid)
		}
	}
	if len(unrecorded) == 0 {
		return
	}
	if err := w.db.RecordBroadcastDays(ctx, unrecorded, today); err == nil {
		for _, cid := range unrecorded {
			w.recordedBroadcastChs[cid] = struct{}{}
		}
	}
}

func (w *ChatWorker) pruneIfDue(ctx context.Context) {
	if w.options.RetentionDays <= 0 {
		return
	}
	today := util.DateKST(w.now())
	w.mu.Lock()
	already := w.lastPrunedKST == today
	w.mu.Unlock()
	if already {
		return
	}
	cutoff := w.now().In(util.SeoulLocation()).AddDate(0, 0, -w.options.RetentionDays)
	if err := w.db.PruneExpiredChat(ctx, util.DateYMD(cutoff), util.DateKST(cutoff)); err == nil {
		w.mu.Lock()
		w.lastPrunedKST = today
		w.mu.Unlock()
	}
}

func (w *ChatWorker) liveFavChzzk(ctx context.Context) ([]string, error) {
	favs, err := w.db.ListFavorites(ctx)
	if err != nil {
		return nil, err
	}
	snap := w.snapshots.Current()
	var out []string
	for _, f := range favs {
		if f.Platform != model.PlatformChzzk {
			continue
		}
		if _, live := snap.FindByChannel(model.PlatformChzzk, f.ChannelID); live {
			out = append(out, f.ChannelID)
		}
	}
	return out, nil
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
	var st struct {
		Content *struct{ Status, ChatChannelID string }
	}
	statusURL := "https://api.chzzk.naver.com/polling/v2/channels/" + url.PathEscape(channelID) + "/live-status"
	if doJSON(ctx, w.hc, http.MethodGet, statusURL, nil, nil, "CHZZK", &st) != nil || st.Content == nil || !strings.EqualFold(st.Content.Status, "OPEN") {
		return "", ""
	}
	chatCID := strings.TrimSpace(st.Content.ChatChannelID)
	var tok struct{ Content *struct{ AccessToken string } }
	tokenURL := "https://comm-api.game.naver.com/nng_main/v1/chats/access-token?channelId=" + url.QueryEscape(chatCID) + "&chatType=STREAMING"
	if chatCID == "" || doJSON(ctx, w.hc, http.MethodGet, tokenURL, nil, nil, "CHZZK", &tok) != nil || tok.Content == nil {
		return "", ""
	}
	return chatCID, strings.TrimSpace(tok.Content.AccessToken)
}

func jitteredDuration(base time.Duration) time.Duration {
	if base <= 0 {
		return 0
	}
	spread := max(int64(1), int64(base)/2)
	return base - base/4 + time.Duration(mathrand.Int64N(spread))
}

func (w *ChatWorker) recordDisconnect(channelID string, err error) {
	w.mu.Lock()
	w.lastError = err.Error()
	w.mu.Unlock()
	if w.statusLog != nil {
		w.statusLog.Add(w.now(), "CHZZK", "chat", "Socket")
	}
	slog.Debug("CHZZK chat socket disconnected", "channelId", channelID, "err", err)
}

func (w *ChatWorker) runSocketLoop(ctx context.Context, channelID string) {
	backoff := chatMinBackoff
	for ctx.Err() == nil {
		chatCID, token := w.openChatAccess(ctx, channelID)
		if chatCID == "" || token == "" {
			if !util.Sleep(ctx, jitteredDuration(max(backoff, 20*time.Second))) {
				return
			}
			backoff = min(backoff*2, chatMaxBackoff)
			continue
		}
		connectedAt := w.now()
		if err := w.connectAndRead(ctx, channelID, chatCID, token); err != nil && ctx.Err() == nil {
			w.recordDisconnect(channelID, err)
		}
		if w.now().Sub(connectedAt) >= chatStableConnDuration {
			backoff = chatMinBackoff
		}
		if !util.Sleep(ctx, jitteredDuration(backoff)) {
			return
		}
		backoff = min(backoff*2, chatMaxBackoff)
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
	for {
		readCtx, cancel := context.WithTimeout(ctx, chatReadTimeout)
		_, data, err := conn.Read(readCtx)
		cancel()
		if err != nil {
			return err
		}
		cmd, senders, err := ParseChatFrame(data)
		if err != nil {
			continue
		}
		if cmd == cmdPing {
			if err := conn.Write(ctx, websocket.MessageText, pongPayload); err != nil {
				return err
			}
		} else if cmd == cmdChat && len(senders) > 0 {
			w.recordSenders(channelID, senders)
		}
	}
}

func chatMessageYMD(msgTimeMs int64, fallback time.Time) int {
	if msgTimeMs >= minValidMsgTimeMs && msgTimeMs <= maxValidMsgTimeMs {
		ts := time.UnixMilli(msgTimeMs)
		diff := fallback.Sub(ts)
		if diff >= -24*time.Hour && diff <= 24*time.Hour {
			return util.DateYMD(ts)
		}
	}
	return util.DateYMD(fallback)
}

func (w *ChatWorker) recordSenders(channelID string, senders []model.ChatSender) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.allowedSet) == 0 && len(w.trackedSet) == 0 {
		return
	}
	now := w.now()
	for _, s := range senders {
		_, ok1 := w.allowedSet[s.SenderChannelID]
		_, ok2 := w.trackedSet[s.SenderChannelID]
		if ok1 || ok2 {
			ymd := chatMessageYMD(s.MessageTimeMs, now)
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
	deltas := make([]model.ChatDelta, 0, len(snap))
	for k, delta := range snap {
		deltas = append(deltas, model.ChatDelta{ChannelID: k.ch, SenderChannelID: k.sender, DateYMD: k.ymd, Delta: delta})
	}
	if err := w.db.IncrementChatCounts(ctx, deltas); err != nil {
		w.mu.Lock()
		for k, delta := range snap {
			w.pending[k] += delta
		}
		w.mu.Unlock()
		return err
	}
	w.mu.Lock()
	w.lastFlushAt = w.now()
	w.mu.Unlock()
	return nil
}

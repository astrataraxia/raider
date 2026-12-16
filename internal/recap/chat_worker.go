package recap

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/astrataraxia/raider/internal/collection"
	"github.com/astrataraxia/raider/internal/config"
	"github.com/astrataraxia/raider/internal/live"
	"github.com/astrataraxia/raider/internal/status"
	"github.com/astrataraxia/raider/internal/store"
	"github.com/coder/websocket"
)

const (
	chatTickInterval     = 15 * time.Second
	chatAccessRetryDelay = 20 * time.Second
	chatSocketRetryDelay = 5 * time.Second
)

type chatKey struct {
	channelID       string
	senderChannelID string
	dateYMD         int
}

type ChatWorker struct {
	options   config.ChatOptions
	favs      *store.FavoriteStore
	chats     *store.ChatCountStore
	snapshots *collection.SnapshotStore
	access    *ChatAccessClient
	statusLog *status.StatusLog
	now       func() time.Time

	mu            sync.Mutex
	pending       map[chatKey]int64
	sockets       map[string]context.CancelFunc
	lastPrunedKST string
	trackedSet    map[string]struct{}
	allowedSet    map[string]struct{}
	lastError     string
}

func NewChatWorker(
	options config.ChatOptions,
	favs *store.FavoriteStore,
	chats *store.ChatCountStore,
	snapshots *collection.SnapshotStore,
	access *ChatAccessClient,
	statusLog *status.StatusLog,
	now func() time.Time,
) *ChatWorker {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	allowed := make(map[string]struct{}, len(options.AllowedSenderIDs))
	for _, id := range options.AllowedSenderIDs {
		allowed[id] = struct{}{}
	}
	return &ChatWorker{
		options:    options,
		favs:       favs,
		chats:      chats,
		snapshots:  snapshots,
		access:     access,
		statusLog:  statusLog,
		now:        now,
		pending:    make(map[chatKey]int64),
		sockets:    make(map[string]context.CancelFunc),
		trackedSet: make(map[string]struct{}),
		allowedSet: allowed,
	}
}

func (w *ChatWorker) Enabled() bool {
	return w.options.Enabled
}

func (w *ChatWorker) ActiveSocketCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.sockets)
}

func (w *ChatWorker) LastError() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.lastError
}

func (w *ChatWorker) Run(ctx context.Context) {
	if !w.options.Enabled {
		return
	}

	var wg sync.WaitGroup
	defer func() {
		w.stopAllSockets()
		wg.Wait()
		_ = w.flushPending(context.Background())
	}()

	for {
		w.refreshTracked(ctx)
		liveChzzk := w.liveFavoriteChzzkChannels(ctx)
		if len(liveChzzk) > 0 {
			_ = w.chats.RecordBroadcastDays(ctx, liveChzzk, DateKST(w.now()))
		}
		w.syncSockets(ctx, &wg, liveChzzk)

		timer := time.NewTimer(chatTickInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}

		_ = w.flushPending(ctx)
		w.pruneIfDue(ctx)
	}
}

func (w *ChatWorker) refreshTracked(ctx context.Context) {
	tracked, err := w.chats.ListTrackedViewers(ctx)
	if err != nil {
		return
	}
	w.mu.Lock()
	w.trackedSet = tracked
	w.mu.Unlock()
}

func (w *ChatWorker) isTracked(senderID string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.allowedSet[senderID]; ok {
		return true
	}
	_, ok := w.trackedSet[senderID]
	return ok
}

func (w *ChatWorker) liveFavoriteChzzkChannels(ctx context.Context) []string {
	favList, err := w.favs.List(ctx)
	if err != nil {
		return nil
	}
	favSet := make(map[string]struct{})
	for _, f := range favList {
		if f.Platform == live.PlatformChzzk {
			favSet[f.ChannelID] = struct{}{}
		}
	}
	if len(favSet) == 0 {
		return nil
	}

	snap := w.snapshots.Current()
	var liveChannels []string
	seen := make(map[string]struct{})
	for _, st := range snap.Live.Streams {
		if st.Platform != live.PlatformChzzk {
			continue
		}
		if _, ok := favSet[st.ChannelID]; !ok {
			continue
		}
		if _, dup := seen[st.ChannelID]; dup {
			continue
		}
		seen[st.ChannelID] = struct{}{}
		liveChannels = append(liveChannels, st.ChannelID)
	}
	return liveChannels
}

func (w *ChatWorker) syncSockets(parentCtx context.Context, wg *sync.WaitGroup, liveChannels []string) {
	desired := make(map[string]struct{}, len(liveChannels))
	for _, ch := range liveChannels {
		desired[ch] = struct{}{}
	}

	w.mu.Lock()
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
		wg.Add(1)
		go func(channelID string) {
			defer wg.Done()
			w.runSocketLoop(sockCtx, channelID)
		}(ch)
	}
	w.mu.Unlock()
}

func (w *ChatWorker) stopAllSockets() {
	w.mu.Lock()
	for ch, cancel := range w.sockets {
		cancel()
		delete(w.sockets, ch)
	}
	w.mu.Unlock()
}

func (w *ChatWorker) runSocketLoop(ctx context.Context, channelID string) {
	for ctx.Err() == nil {
		access, err := w.access.TryOpen(ctx, channelID)
		if err != nil || access == nil {
			if !sleepCtx(ctx, chatAccessRetryDelay) {
				return
			}
			continue
		}
		if err := w.connectAndRead(ctx, channelID, access); err != nil && ctx.Err() == nil {
			w.mu.Lock()
			w.lastError = err.Error()
			w.mu.Unlock()
			if w.statusLog != nil {
				w.statusLog.Add(w.now(), "CHZZK", "chat", "Socket")
			}
			slog.Debug("CHZZK chat socket disconnected", "channelId", channelID, "err", err)
		}
		if !sleepCtx(ctx, chatSocketRetryDelay) {
			return
		}
	}
}

func (w *ChatWorker) connectAndRead(ctx context.Context, channelID string, access *ChatAccess) error {
	wsURL := fmt.Sprintf("wss://kr-ss%d.chat.naver.com/chat", ServerNumber(access.ChatChannelID))
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		return err
	}
	defer conn.CloseNow()

	connectMsg := map[string]any{
		"ver":   "2",
		"cmd":   100,
		"svcid": "game",
		"cid":   access.ChatChannelID,
		"tid":   1,
		"bdy": map[string]any{
			"accTkn":  access.AccessToken,
			"auth":    "READ",
			"devType": 2001,
		},
	}
	payload, _ := json.Marshal(connectMsg)
	if err := conn.Write(ctx, websocket.MessageText, payload); err != nil {
		return err
	}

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
			pong, _ := json.Marshal(map[string]any{"cmd": cmdPong, "ver": "2"})
			if err := conn.Write(ctx, websocket.MessageText, pong); err != nil {
				return err
			}
			continue
		}
		if cmd == cmdChat && len(senders) > 0 {
			dateYMD := DateYMD(w.now())
			w.mu.Lock()
			for _, s := range senders {
				if _, ok := w.allowedSet[s.SenderChannelID]; !ok {
					if _, tracked := w.trackedSet[s.SenderChannelID]; !tracked {
						continue
					}
				}
				k := chatKey{
					channelID:       channelID,
					senderChannelID: s.SenderChannelID,
					dateYMD:         dateYMD,
				}
				w.pending[k]++
			}
			w.mu.Unlock()
		}
	}
}

func (w *ChatWorker) flushPending(ctx context.Context) error {
	w.mu.Lock()
	if len(w.pending) == 0 {
		w.mu.Unlock()
		return nil
	}
	snapshot := w.pending
	w.pending = make(map[chatKey]int64)
	w.mu.Unlock()

	deltas := make([]store.ChatDelta, 0, len(snapshot))
	for k, delta := range snapshot {
		deltas = append(deltas, store.ChatDelta{
			ChannelID:       k.channelID,
			SenderChannelID: k.senderChannelID,
			DateYMD:         k.dateYMD,
			Delta:           delta,
		})
	}
	if err := w.chats.IncrementCounts(ctx, deltas); err != nil {
		// Re-queue on failure
		w.mu.Lock()
		for k, delta := range snapshot {
			w.pending[k] += delta
		}
		w.mu.Unlock()
		return err
	}
	return nil
}

func (w *ChatWorker) pruneIfDue(ctx context.Context) {
	if w.options.RetentionDays <= 0 {
		return
	}
	todayKST := DateKST(w.now())
	w.mu.Lock()
	if w.lastPrunedKST == todayKST {
		w.mu.Unlock()
		return
	}
	w.lastPrunedKST = todayKST
	w.mu.Unlock()

	cutoff := NowSeoul(w.now()).AddDate(0, 0, -w.options.RetentionDays)
	_ = w.chats.PruneExpired(ctx, DateYMD(cutoff), DateKST(cutoff))
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

package live

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/astrataraxia/raider/internal/config"
	"golang.org/x/text/unicode/norm"
	"log/slog"
	"maps"
	"math/rand/v2"
	"net"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Platform string
type ErrorKind string

const (
	PlatformChzzk     Platform  = "chzzk"
	PlatformSoop      Platform  = "soop"
	MaxFeaturedPicks            = 10
	StaleAfter                  = 20 * time.Minute
	StatusLogCapacity           = 30
	ErrNetwork        ErrorKind = "Network"
	ErrServer         ErrorKind = "Server"
	ErrTimeout        ErrorKind = "Timeout"
	ErrAuthentication ErrorKind = "Authentication"
	ErrForbidden      ErrorKind = "Forbidden"
	ErrRateLimited    ErrorKind = "RateLimited"
	ErrContract       ErrorKind = "Contract"
	ErrDomain         ErrorKind = "Domain"
	ErrConfiguration  ErrorKind = "Configuration"
)

var AllPlatforms = []Platform{PlatformChzzk, PlatformSoop}

func ParsePlatform(raw string) (Platform, error) {
	if p := Platform(strings.ToLower(strings.TrimSpace(raw))); p == PlatformChzzk || p == PlatformSoop {
		return p, nil
	}
	return "", fmt.Errorf("unknown platform %q", raw)
}
func (p Platform) Label() string { return strings.ToUpper(string(p)) }
func (p Platform) DisplayName() string {
	return map[Platform]string{PlatformChzzk: "Chzzk", PlatformSoop: "Soop"}[p]
}
func (p Platform) Order() int {
	return map[Platform]int{PlatformChzzk: 0, PlatformSoop: 1}[p]
}

type Stream struct {
	Platform                                                            Platform
	BroadcastID, ChannelID, StreamerName, Title, ThumbnailURL, WatchURL string
	ViewerCount                                                         int
	Tags                                                                []string
	ObservedAt                                                          time.Time
}

func NewStream(platform Platform, broadcastID, channelID, streamerName, title string, viewerCount int, thumbnailURL, watchURL string, tags []string, observedAt time.Time) (Stream, error) {
	if (platform != PlatformChzzk && platform != PlatformSoop) || viewerCount < 0 {
		return Stream{}, fmt.Errorf("invalid stream")
	}
	req := [4]string{broadcastID, channelID, streamerName, title}
	for i, v := range req {
		if v = strings.TrimSpace(v); v == "" {
			return Stream{}, fmt.Errorf("empty required field")
		}
		req[i] = norm.NFC.String(v)
	}
	wURL, ok := parseHTTPURL(watchURL)
	if !ok {
		return Stream{}, fmt.Errorf("invalid watchUrl")
	}
	tURL, _ := parseHTTPURL(thumbnailURL)
	seen := make(map[string]struct{}, len(tags))
	var cleanTags []string
	for _, t := range tags {
		if t = strings.TrimSpace(t); t != "" {
			nfc := norm.NFC.String(t)
			if u := strings.ToUpper(nfc); func() bool { _, dup := seen[u]; seen[u] = struct{}{}; return !dup }() {
				cleanTags = append(cleanTags, nfc)
			}
		}
	}
	return Stream{platform, req[0], req[1], req[2], req[3], tURL, wURL, viewerCount, cleanTags, observedAt}, nil
}
func (s Stream) MatchesQuery(q string) bool {
	return strings.Contains(strings.ToUpper(s.StreamerName), q) ||
		strings.Contains(strings.ToUpper(s.Title), q) ||
		slices.ContainsFunc(s.Tags, func(t string) bool { return strings.Contains(strings.ToUpper(t), q) })
}
func NormalizeSearch(v string) string { return strings.ToUpper(norm.NFC.String(strings.TrimSpace(v))) }
func OrderAndDeduplicate(streams []Stream) []Stream {
	type key struct {
		p  Platform
		id string
	}
	unique := make(map[key]Stream, len(streams))
	for _, s := range streams {
		k := key{s.Platform, s.BroadcastID}
		if cur, ok := unique[k]; !ok || s.ViewerCount > cur.ViewerCount || (s.ViewerCount == cur.ViewerCount && (s.ObservedAt.After(cur.ObservedAt) || (s.ObservedAt.Equal(cur.ObservedAt) && s.Title < cur.Title))) {
			unique[k] = s
		}
	}
	out := slices.Collect(maps.Values(unique))
	slices.SortFunc(out, func(a, b Stream) int {
		return cmp.Or(cmp.Compare(b.ViewerCount, a.ViewerCount), cmp.Compare(a.Platform.Order(), b.Platform.Order()), cmp.Compare(a.BroadcastID, b.BroadcastID))
	})
	return out
}
func parseHTTPURL(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !u.IsAbs() || (strings.ToLower(u.Scheme) != "http" && strings.ToLower(u.Scheme) != "https") {
		return "", false
	}
	return u.String(), true
}

type FavoriteRef struct {
	Platform            Platform
	ChannelID, Category string
}
type FeaturedPick struct {
	Platform, PlatformLabel, ChannelID, StreamerName, Title, ThumbnailURL, WatchURL, Line string
	ViewerCount                                                                           int
	Tags                                                                                  []string
}

func BuildFeaturedPicks(streams []Stream, favorites []FavoriteRef, rng *rand.Rand) []FeaturedPick {
	type key struct {
		p  Platform
		id string
	}
	byCh := make(map[key]FavoriteRef, len(favorites))
	for _, f := range favorites {
		if k := (key{f.Platform, f.ChannelID}); byCh[k].ChannelID == "" {
			byCh[k] = f
		}
	}
	var matches []Stream
	for _, s := range streams {
		if _, ok := byCh[key{s.Platform, s.ChannelID}]; ok {
			matches = append(matches, s)
		}
	}
	if len(matches) == 0 {
		return nil
	}
	shuffle := rand.Shuffle
	if rng != nil {
		shuffle = rng.Shuffle
	}
	shuffle(len(matches), func(i, j int) { matches[i], matches[j] = matches[j], matches[i] })
	matches = matches[:min(len(matches), MaxFeaturedPicks)]
	out := make([]FeaturedPick, len(matches))
	for i, s := range matches {
		line := byCh[key{s.Platform, s.ChannelID}].Category
		if len(s.Tags) > 0 {
			line = s.Tags[0]
		}
		out[i] = FeaturedPick{string(s.Platform), s.Platform.Label(), s.ChannelID, s.StreamerName, s.Title, s.ThumbnailURL, s.WatchURL, line, s.ViewerCount, s.Tags}
	}
	return out
}
func (k ErrorKind) CanRetryImmediately() bool {
	return k == ErrNetwork || k == ErrServer || k == ErrTimeout
}

type CollectionError struct {
	Kind    ErrorKind
	Message string
	Cause   error
}

func (e *CollectionError) Unwrap() error { return e.Cause }
func (e *CollectionError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("%s: %v", e.Message, e.Cause)
	}
	return e.Message
}
func NewError(kind ErrorKind, msg string, cause error) *CollectionError {
	return &CollectionError{kind, msg, cause}
}
func HTTPError(platform string, code int) *CollectionError {
	kind := map[int]ErrorKind{401: ErrAuthentication, 403: ErrForbidden, 408: ErrTimeout, 429: ErrRateLimited}[code]
	if kind == "" {
		kind = ErrContract
		if code >= 500 {
			kind = ErrServer
		}
	}
	return NewError(kind, fmt.Sprintf("%s request failed with HTTP %d.", platform, code), nil)
}
func ClassifyRequestError(platform string, err error, parentCtx context.Context) *CollectionError {
	var ce *CollectionError
	if err == nil || errors.As(err, &ce) {
		return ce
	}
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.Is(err, context.Canceled) && parentCtx.Err() == nil) || (errors.As(err, &netErr) && netErr.Timeout()) {
		return NewError(ErrTimeout, platform+" request timed out.", err)
	}
	var synErr *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &synErr) || errors.As(err, &typeErr) {
		return NewError(ErrContract, platform+" response contract was invalid.", err)
	}
	return NewError(ErrNetwork, platform+" network request failed.", err)
}
func Sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

type PlatformState struct {
	Platform                     Platform
	Streams, SettledStreams      []Stream
	LastSuccessAt, LastAttemptAt *time.Time
	Error                        *ErrorKind
	IsPartial                    bool
	LastDuration                 *time.Duration
}

func (s PlatformState) AttemptCompleted() bool { return s.LastAttemptAt != nil }

type Snapshot struct {
	Streams    []Stream
	Platforms  map[Platform]PlatformState
	ObservedAt time.Time
	Version    int64
}

func NewSnapshot(streams []Stream, at time.Time) *Snapshot {
	return &Snapshot{Streams: OrderAndDeduplicate(streams), ObservedAt: at}
}
func (s *Snapshot) Search(platform *Platform, tag, query string) []Stream {
	if s == nil {
		return nil
	}
	nt, nq := NormalizeSearch(tag), NormalizeSearch(query)
	var out []Stream
	for _, st := range s.Streams {
		if (platform == nil || st.Platform == *platform) &&
			(nt == "" || slices.ContainsFunc(st.Tags, func(t string) bool { return NormalizeSearch(t) == nt })) &&
			(nq == "" || st.MatchesQuery(nq)) {
			out = append(out, st)
		}
	}
	return out
}
func (s *Snapshot) IsReady() bool {
	if s == nil || len(s.Platforms) == 0 {
		return false
	}
	for _, st := range s.Platforms {
		if !st.AttemptCompleted() {
			return false
		}
	}
	return true
}
func (s *Snapshot) SettledStreams() []Stream {
	if s == nil {
		return nil
	}
	var all []Stream
	for _, st := range s.Platforms {
		all = append(all, st.SettledStreams...)
	}
	return OrderAndDeduplicate(all)
}

type SnapshotStore struct {
	mu       sync.Mutex
	complete map[Platform][]Stream
	current  atomic.Pointer[Snapshot]
}

func NewSnapshotStore(platforms []Platform) *SnapshotStore {
	states := make(map[Platform]PlatformState, len(platforms))
	for _, p := range platforms {
		states[p] = PlatformState{Platform: p}
	}
	s := &SnapshotStore{complete: make(map[Platform][]Stream, len(platforms))}
	s.current.Store(&Snapshot{Platforms: states})
	return s
}
func (s *SnapshotStore) Current() *Snapshot { return s.current.Load() }
func (s *SnapshotStore) update(p Platform, at time.Time, fn func(PlatformState) PlatformState) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := s.current.Load()
	prev, ok := snap.Platforms[p]
	if !ok || (prev.LastAttemptAt != nil && !at.After(*prev.LastAttemptAt)) {
		return false
	}
	states := maps.Clone(snap.Platforms)
	states[p] = fn(prev)
	var all []Stream
	for _, st := range states {
		all = append(all, st.Streams...)
	}
	s.current.Store(&Snapshot{OrderAndDeduplicate(all), states, at, snap.Version + 1})
	return true
}
func (s *SnapshotStore) ApplySuccess(p Platform, streams []Stream, at time.Time, dur *time.Duration) bool {
	c := slices.Clone(streams)
	return s.update(p, at, func(PlatformState) PlatformState {
		s.complete[p] = c
		t := at
		return PlatformState{Platform: p, Streams: c, SettledStreams: c, LastSuccessAt: &t, LastAttemptAt: &t, LastDuration: dur}
	})
}
func (s *SnapshotStore) ApplyPartial(p Platform, streams []Stream, at time.Time) {
	c := slices.Clone(streams)
	s.update(p, at, func(prev PlatformState) PlatformState { prev.Streams, prev.IsPartial = c, true; return prev })
}
func (s *SnapshotStore) ApplyFailure(p Platform, kind ErrorKind, at time.Time, dur *time.Duration) bool {
	return s.update(p, at, func(prev PlatformState) PlatformState {
		t, k := at, kind
		prev.Streams, prev.LastAttemptAt, prev.Error, prev.IsPartial, prev.LastDuration = slices.Clone(s.complete[p]), &t, &k, false, dur
		return prev
	})
}

type PartialPublisher func([]Stream)
type Source interface {
	Platform() Platform
	Collect(context.Context, PartialPublisher) ([]Stream, error)
}
type Worker struct {
	source     Source
	snapshots  *SnapshotStore
	options    config.CollectionOptions
	statusLog  *StatusLog
	now        func() time.Time
	collecting atomic.Bool
	collectMu  sync.Mutex
}

func NewWorker(src Source, snaps *SnapshotStore, opts config.CollectionOptions, reg *Registry, log *StatusLog, now func() time.Time) *Worker {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	w := &Worker{source: src, snapshots: snaps, options: opts, statusLog: log, now: now}
	if reg != nil {
		reg.Register(w)
	}
	return w
}
func (w *Worker) IsCollecting() bool { return w.collecting.Load() }
func (w *Worker) CollectOnce(ctx context.Context) {
	if !w.collectMu.TryLock() {
		return
	}
	w.collecting.Store(true)
	defer func() { w.collecting.Store(false); w.collectMu.Unlock() }()
	started, p, timeout := time.Now(), w.source.Platform(), w.options.CollectionTimeout
	if timeout <= 0 {
		timeout = 3 * time.Minute
	}
	for attempt := range 2 {
		aCtx, cancel := context.WithTimeout(ctx, timeout)
		streams, err := w.source.Collect(aCtx, func(part []Stream) { w.snapshots.ApplyPartial(p, part, w.now()) })
		cancel()
		if err == nil {
			dur := time.Since(started)
			w.snapshots.ApplySuccess(p, streams, w.now(), &dur)
			slog.Info("Platform collection completed", "platform", p.DisplayName(), "streams", len(streams), "ms", dur.Milliseconds())
			return
		}
		ce := ClassifyRequestError(p.DisplayName(), err, ctx)
		if attempt == 0 && ce.Kind.CanRetryImmediately() && ctx.Err() == nil {
			if w.statusLog != nil {
				w.statusLog.Add(w.now(), p.Label(), "collect 재시도", string(ce.Kind))
			}
			if w.options.RetryMaximumDelay > 0 {
				lo := max(0, int(w.options.RetryMinimumDelay.Milliseconds()))
				hi := max(lo+1, int(w.options.RetryMaximumDelay.Milliseconds())+1)
				if !Sleep(ctx, time.Duration(lo+rand.IntN(hi-lo))*time.Millisecond) {
					return
				}
			}
			continue
		}
		dur := time.Since(started)
		w.snapshots.ApplyFailure(p, ce.Kind, w.now(), &dur)
		slog.Warn("Platform collection failed", "platform", p.DisplayName(), "errorKind", ce.Kind, "ms", dur.Milliseconds())
		if w.statusLog != nil {
			w.statusLog.Add(w.now(), p.Label(), "collect", string(ce.Kind))
		}
		return
	}
}
func (w *Worker) Run(ctx context.Context) {
	if !w.options.Enabled {
		return
	}
	poll := w.options.PollInterval
	if poll <= 0 {
		poll = 10 * time.Minute
	}
	for w.CollectOnce(ctx); Sleep(ctx, poll); {
	}
}

type Registry struct {
	mu      sync.Mutex
	workers []*Worker
}

func NewRegistry() *Registry { return &Registry{} }
func (r *Registry) Register(w *Worker) {
	if w != nil {
		r.mu.Lock()
		r.workers = append(r.workers, w)
		r.mu.Unlock()
	}
}
func (r *Registry) TriggerCollectAll() {
	r.mu.Lock()
	ws := slices.Clone(r.workers)
	r.mu.Unlock()
	for _, w := range ws {
		go w.CollectOnce(context.Background())
	}
}
func (r *Registry) IsAnyCollecting() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.ContainsFunc(r.workers, (*Worker).IsCollecting)
}

type StatusEvent struct {
	At                             time.Time
	Platform, Operation, ErrorKind string
}
type StatusLog struct {
	mu     sync.Mutex
	events []StatusEvent
}

func NewStatusLog() *StatusLog { return &StatusLog{events: make([]StatusEvent, 0, StatusLogCapacity)} }
func (l *StatusLog) Add(at time.Time, platform, operation, errorKind string) {
	if strings.TrimSpace(platform) == "" || strings.TrimSpace(operation) == "" || strings.TrimSpace(errorKind) == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.events) >= StatusLogCapacity {
		l.events = l.events[1:]
	}
	l.events = append(l.events, StatusEvent{at, platform, operation, errorKind})
}
func (l *StatusLog) Recent() []StatusEvent {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := slices.Clone(l.events)
	slices.Reverse(out)
	return out
}
func MemoryBytes() int64 {
	if data, err := os.ReadFile("/proc/self/statm"); err == nil {
		if f := strings.Fields(string(data)); len(f) >= 2 {
			if pages, err := strconv.ParseInt(f[1], 10, 64); err == nil && pages > 0 {
				return pages * int64(os.Getpagesize())
			}
		}
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.Sys)
}
func MemoryLimitBytes() *int64 {
	for _, path := range []string{"/sys/fs/cgroup/memory.max", "/sys/fs/cgroup/memory/memory.limit_in_bytes"} {
		if data, err := os.ReadFile(path); err == nil {
			if b, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64); err == nil && b > 0 && b < (1<<60) {
				return &b
			}
		}
	}
	return nil
}

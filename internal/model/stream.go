package model

import (
	"cmp"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/astrataraxia/raider/pkg/apperr"
	"golang.org/x/text/unicode/norm"
)

type Platform string

const (
	PlatformChzzk     Platform = "chzzk"
	PlatformSoop      Platform = "soop"
	MaxFeaturedPicks           = 10
	StaleAfter                 = 20 * time.Minute
	StatusLogCapacity          = 30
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

type PlatformState struct {
	Platform                     Platform
	Streams, SettledStreams      []Stream
	LastSuccessAt, LastAttemptAt *time.Time
	Error                        *apperr.ErrorKind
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

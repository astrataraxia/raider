package model

import (
	"cmp"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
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

type ChannelKey struct {
	Platform  Platform
	ChannelID string
}

func (p Platform) Valid() bool { return p == PlatformChzzk || p == PlatformSoop }

func ParsePlatform(raw string) (Platform, error) {
	if p := Platform(strings.ToLower(strings.TrimSpace(raw))); p.Valid() {
		return p, nil
	}
	return "", fmt.Errorf("unknown platform %q", raw)
}

func (p Platform) Label() string {
	switch p {
	case PlatformChzzk:
		return "CHZZK"
	case PlatformSoop:
		return "SOOP"
	default:
		return strings.ToUpper(string(p))
	}
}

func (p Platform) DisplayName() string {
	switch p {
	case PlatformChzzk:
		return "Chzzk"
	case PlatformSoop:
		return "Soop"
	default:
		return ""
	}
}

func (p Platform) Order() int {
	switch p {
	case PlatformChzzk:
		return 0
	case PlatformSoop:
		return 1
	default:
		return 2
	}
}

type Stream struct {
	Platform                                                            Platform
	BroadcastID, ChannelID, StreamerName, Title, ThumbnailURL, WatchURL string
	ViewerCount                                                         int
	Tags                                                                []string
	ObservedAt                                                          time.Time

	searchName  string
	searchTitle string
	searchTags  []string
	searchReady bool
}

func normalizeTags(tags []string) ([]string, []string) {
	if len(tags) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(tags))
	clean := make([]string, 0, len(tags))
	upper := make([]string, 0, len(tags))
	for _, t := range tags {
		if t = strings.TrimSpace(t); t == "" {
			continue
		}
		nfc := norm.NFC.String(t)
		u := strings.ToUpper(nfc)
		if _, dup := seen[u]; !dup {
			seen[u] = struct{}{}
			clean = append(clean, nfc)
			upper = append(upper, u)
		}
	}
	return clean, upper
}

func NewStream(platform Platform, broadcastID, channelID, streamerName, title string, viewerCount int, thumbnailURL, watchURL string, tags []string, observedAt time.Time) (Stream, error) {
	if !platform.Valid() || viewerCount < 0 {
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
	cleanTags, searchTags := normalizeTags(tags)
	return Stream{
		Platform:     platform,
		BroadcastID:  req[0],
		ChannelID:    req[1],
		StreamerName: req[2],
		Title:        req[3],
		ThumbnailURL: tURL,
		WatchURL:     wURL,
		ViewerCount:  viewerCount,
		Tags:         cleanTags,
		ObservedAt:   observedAt,
		searchName:   strings.ToUpper(req[2]),
		searchTitle:  strings.ToUpper(req[3]),
		searchTags:   searchTags,
		searchReady:  true,
	}, nil
}

func (s Stream) MatchesQuery(q string) bool {
	if s.searchReady {
		return strings.Contains(s.searchName, q) ||
			strings.Contains(s.searchTitle, q) ||
			slices.ContainsFunc(s.searchTags, func(t string) bool { return strings.Contains(t, q) })
	}
	return strings.Contains(strings.ToUpper(s.StreamerName), q) ||
		strings.Contains(strings.ToUpper(s.Title), q) ||
		slices.ContainsFunc(s.Tags, func(t string) bool { return strings.Contains(strings.ToUpper(t), q) })
}

func (s Stream) matchesTag(normTag string) bool {
	if s.searchReady {
		return slices.Contains(s.searchTags, normTag)
	}
	return slices.ContainsFunc(s.Tags, func(t string) bool { return NormalizeSearch(t) == normTag })
}

func NormalizeSearch(v string) string { return strings.ToUpper(norm.NFC.String(strings.TrimSpace(v))) }

func CompareStreams(a, b Stream) int {
	return cmp.Or(cmp.Compare(b.ViewerCount, a.ViewerCount), cmp.Compare(a.Platform.Order(), b.Platform.Order()), cmp.Compare(a.BroadcastID, b.BroadcastID))
}

func OrderAndDeduplicate(streams []Stream) []Stream {
	if len(streams) == 0 {
		return nil
	}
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
	out := make([]Stream, 0, len(unique))
	for _, s := range unique {
		out = append(out, s)
	}
	slices.SortFunc(out, CompareStreams)
	return out
}

func MergeSortedDisjoint(a, b []Stream) []Stream {
	out := make([]Stream, 0, len(a)+len(b))
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if CompareStreams(a[i], b[j]) <= 0 {
			out = append(out, a[i])
			i++
		} else {
			out = append(out, b[j])
			j++
		}
	}
	out = append(out, a[i:]...)
	out = append(out, b[j:]...)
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

	indexOnce   sync.Once
	byChannel   map[ChannelKey]Stream
	settledByCh map[ChannelKey]Stream
	popularOnce sync.Once
	popularTags []string
}

func NewSnapshot(streams []Stream, at time.Time) *Snapshot {
	return &Snapshot{Streams: OrderAndDeduplicate(streams), ObservedAt: at}
}

func (s *Snapshot) initIndex() {
	s.indexOnce.Do(func() {
		byCh := make(map[ChannelKey]Stream, len(s.Streams))
		for _, st := range s.Streams {
			k := ChannelKey{Platform: st.Platform, ChannelID: st.ChannelID}
			if _, exists := byCh[k]; !exists {
				byCh[k] = st
			}
		}
		s.byChannel = byCh

		totalSettled := 0
		for _, ps := range s.Platforms {
			if ps.IsPartial {
				totalSettled += len(ps.SettledStreams)
			} else {
				totalSettled += len(ps.Streams)
			}
		}
		settled := make(map[ChannelKey]Stream, totalSettled)
		for _, ps := range s.Platforms {
			src := ps.Streams
			if ps.IsPartial {
				src = ps.SettledStreams
			}
			for _, st := range src {
				k := ChannelKey{Platform: st.Platform, ChannelID: st.ChannelID}
				if _, exists := settled[k]; !exists {
					settled[k] = st
				}
			}
		}
		s.settledByCh = settled
	})
}

func (s *Snapshot) FindByChannel(p Platform, channelID string) (Stream, bool) {
	if s == nil {
		return Stream{}, false
	}
	s.initIndex()
	st, ok := s.byChannel[ChannelKey{Platform: p, ChannelID: channelID}]
	return st, ok
}

func (s *Snapshot) SettledByChannel() map[ChannelKey]Stream {
	if s == nil {
		return nil
	}
	s.initIndex()
	return s.settledByCh
}

func (s *Snapshot) PopularTags(limit int) []string {
	if s == nil || limit <= 0 {
		return nil
	}
	s.popularOnce.Do(func() {
		type tagCount struct {
			count int
			label string
		}
		byKey := make(map[string]int, 128)
		items := make([]tagCount, 0, 128)
		for _, st := range s.Streams {
			for i, tag := range st.Tags {
				var k string
				if st.searchReady && i < len(st.searchTags) {
					k = st.searchTags[i]
				} else {
					k = strings.ToUpper(tag)
				}
				if idx, ok := byKey[k]; ok {
					items[idx].count++
				} else {
					byKey[k] = len(items)
					items = append(items, tagCount{count: 1, label: tag})
				}
			}
		}
		slices.SortFunc(items, func(a, b tagCount) int {
			return cmp.Or(cmp.Compare(b.count, a.count), cmp.Compare(a.label, b.label))
		})
		out := make([]string, len(items))
		for i, it := range items {
			out[i] = it.label
		}
		s.popularTags = out
	})
	return s.popularTags[:min(len(s.popularTags), limit)]
}

func (s *Snapshot) Search(platform *Platform, tag, query string) []Stream {
	if s == nil {
		return nil
	}
	nt, nq := NormalizeSearch(tag), NormalizeSearch(query)
	if platform == nil && nt == "" && nq == "" {
		return slices.Clone(s.Streams)
	}
	out := make([]Stream, 0, min(len(s.Streams), 64))
	for _, st := range s.Streams {
		if (platform == nil || st.Platform == *platform) &&
			(nt == "" || st.matchesTag(nt)) &&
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
	total := 0
	for _, st := range s.Platforms {
		total += len(st.SettledStreams)
	}
	if total == 0 {
		return nil
	}
	all := make([]Stream, 0, total)
	for _, st := range s.Platforms {
		all = append(all, st.SettledStreams...)
	}
	return OrderAndDeduplicate(all)
}

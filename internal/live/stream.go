package live

import (
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"
)

type Stream struct {
	Platform     Platform
	BroadcastID  string
	ChannelID    string
	StreamerName string
	Title        string
	ViewerCount  int
	ThumbnailURL string
	WatchURL     string
	Tags         []string
	ObservedAt   time.Time
}

func NewStream(
	platform Platform,
	broadcastID string,
	channelID string,
	streamerName string,
	title string,
	viewerCount int,
	thumbnailURL string,
	watchURL string,
	tags []string,
	observedAt time.Time,
) (Stream, error) {
	if platform != PlatformChzzk && platform != PlatformSoop {
		return Stream{}, fmt.Errorf("invalid platform: %q", platform)
	}
	if viewerCount < 0 {
		return Stream{}, fmt.Errorf("viewerCount must be non-negative: %d", viewerCount)
	}
	bID, err := normalizeRequired(broadcastID, "broadcastId")
	if err != nil {
		return Stream{}, err
	}
	cID, err := normalizeRequired(channelID, "channelId")
	if err != nil {
		return Stream{}, err
	}
	sName, err := normalizeRequired(streamerName, "streamerName")
	if err != nil {
		return Stream{}, err
	}
	ttl, err := normalizeRequired(title, "title")
	if err != nil {
		return Stream{}, err
	}
	wURL, ok := parseHTTPURL(watchURL)
	if !ok {
		return Stream{}, fmt.Errorf("watchUrl must be an absolute HTTP or HTTPS URL")
	}
	var tURL string
	if parsed, ok := parseHTTPURL(thumbnailURL); ok {
		tURL = parsed
	}

	return Stream{
		Platform:     platform,
		BroadcastID:  bID,
		ChannelID:    cID,
		StreamerName: sName,
		Title:        ttl,
		ViewerCount:  viewerCount,
		ThumbnailURL: tURL,
		WatchURL:     wURL,
		Tags:         normalizeTags(tags),
		ObservedAt:   observedAt,
	}, nil
}

func (s Stream) MatchesQuery(normalizedUpperQuery string) bool {
	if containsFold(s.StreamerName, normalizedUpperQuery) || containsFold(s.Title, normalizedUpperQuery) {
		return true
	}
	for _, tag := range s.Tags {
		if containsFold(tag, normalizedUpperQuery) {
			return true
		}
	}
	return false
}

func NormalizeSearch(value string) string {
	return strings.ToUpper(norm.NFC.String(strings.TrimSpace(value)))
}

func OrderAndDeduplicate(streams []Stream) []Stream {
	type key struct {
		platform    Platform
		broadcastID string
	}
	unique := make(map[key]Stream, len(streams))
	for _, s := range streams {
		k := key{platform: s.Platform, broadcastID: s.BroadcastID}
		if cur, ok := unique[k]; !ok || isPreferred(s, cur) {
			unique[k] = s
		}
	}

	out := make([]Stream, 0, len(unique))
	for _, s := range unique {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ViewerCount != out[j].ViewerCount {
			return out[i].ViewerCount > out[j].ViewerCount
		}
		if out[i].Platform.Order() != out[j].Platform.Order() {
			return out[i].Platform.Order() < out[j].Platform.Order()
		}
		return out[i].BroadcastID < out[j].BroadcastID
	})
	return out
}

func isPreferred(candidate, current Stream) bool {
	if candidate.ViewerCount != current.ViewerCount {
		return candidate.ViewerCount > current.ViewerCount
	}
	if !candidate.ObservedAt.Equal(current.ObservedAt) {
		return candidate.ObservedAt.After(current.ObservedAt)
	}
	return candidate.Title < current.Title
}

func normalizeRequired(value, field string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", fmt.Errorf("%s: a non-empty value is required", field)
	}
	return norm.NFC.String(trimmed), nil
}

func normalizeTags(tags []string) []string {
	if len(tags) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(tags))
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		trimmed := strings.TrimSpace(t)
		if trimmed == "" {
			continue
		}
		nfc := norm.NFC.String(trimmed)
		upper := strings.ToUpper(nfc)
		if _, ok := seen[upper]; ok {
			continue
		}
		seen[upper] = struct{}{}
		out = append(out, nfc)
	}
	return out
}

func parseHTTPURL(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	u, err := url.Parse(trimmed)
	if err != nil || !u.IsAbs() {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	return u.String(), true
}

func containsFold(haystack, normalizedUpperNeedle string) bool {
	return strings.Contains(strings.ToUpper(haystack), normalizedUpperNeedle)
}

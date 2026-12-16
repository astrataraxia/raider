package store

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/astrataraxia/raider/internal/collection"
	"github.com/astrataraxia/raider/internal/live"
)

type FavoriteView struct {
	Platform     string `json:"platform"`
	ChannelID    string `json:"channelId"`
	StreamerName string `json:"streamerName"`
	Status       string `json:"status"`
	WatchURL     string `json:"watchUrl"`
	ViewerCount  *int   `json:"viewerCount"`
	Category     string `json:"category"`
}

type FavoriteCatalog struct {
	store     *FavoriteStore
	snapshots *collection.SnapshotStore
	now       func() time.Time
}

func NewFavoriteCatalog(store *FavoriteStore, snapshots *collection.SnapshotStore, now func() time.Time) *FavoriteCatalog {
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &FavoriteCatalog{
		store:     store,
		snapshots: snapshots,
		now:       now,
	}
}

func (c *FavoriteCatalog) List(ctx context.Context) ([]FavoriteView, error) {
	favs, err := c.store.List(ctx)
	if err != nil {
		return nil, err
	}
	snap := c.snapshots.Current()
	type key struct {
		platform  live.Platform
		channelID string
	}
	streamMap := make(map[key]live.Stream)
	for _, st := range snap.Platforms {
		src := st.Streams
		if st.IsPartial {
			src = st.SettledStreams
		}
		for _, s := range src {
			k := key{platform: s.Platform, channelID: s.ChannelID}
			if _, ok := streamMap[k]; !ok {
				streamMap[k] = s
			}
		}
	}

	now := c.now()
	views := make([]FavoriteView, 0, len(favs))
	for _, fav := range favs {
		state := snap.Platforms[fav.Platform]
		isDelayed := !state.IsPartial && (state.Error != nil ||
			state.LastSuccessAt == nil ||
			now.Sub(*state.LastSuccessAt) > collection.StaleAfter)

		stream, isLive := streamMap[key{platform: fav.Platform, channelID: fav.ChannelID}]
		status := "live"
		if isDelayed {
			status = "delayed"
		} else if !isLive {
			status = "offline"
		}

		watchURL := channelPage(fav.Platform, fav.ChannelID)
		if isLive && stream.WatchURL != "" {
			watchURL = stream.WatchURL
		}
		var viewers *int
		if status == "live" && isLive {
			v := stream.ViewerCount
			viewers = &v
		}

		views = append(views, FavoriteView{
			Platform:     string(fav.Platform),
			ChannelID:    fav.ChannelID,
			StreamerName: fav.StreamerName,
			Status:       status,
			WatchURL:     watchURL,
			ViewerCount:  viewers,
			Category:     fav.Category,
		})
	}

	sort.Slice(views, func(i, j int) bool {
		ri, rj := statusRank(views[i].Status), statusRank(views[j].Status)
		if ri != rj {
			return ri < rj
		}
		li, lj := strings.ToLower(views[i].StreamerName), strings.ToLower(views[j].StreamerName)
		if li != lj {
			return li < lj
		}
		if views[i].Platform != views[j].Platform {
			return views[i].Platform < views[j].Platform
		}
		return views[i].ChannelID < views[j].ChannelID
	})
	return views, nil
}

func (c *FavoriteCatalog) FindCurrent(platform live.Platform, channelID string) (live.Stream, bool) {
	snap := c.snapshots.Current()
	for _, s := range snap.Live.Streams {
		if s.Platform == platform && s.ChannelID == channelID {
			return s, true
		}
	}
	return live.Stream{}, false
}

func statusRank(status string) int {
	switch status {
	case "live":
		return 0
	case "offline":
		return 1
	default:
		return 2
	}
}

func channelPage(platform live.Platform, channelID string) string {
	switch platform {
	case live.PlatformChzzk:
		return "https://chzzk.naver.com/live/" + channelID
	case live.PlatformSoop:
		return "https://www.sooplive.com/station/" + channelID
	default:
		return ""
	}
}

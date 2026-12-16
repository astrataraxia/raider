package live

import "math/rand/v2"

const MaxFeaturedPicks = 10

type FavoriteRef struct {
	Platform  Platform
	ChannelID string
	Category  string
}

type FeaturedPick struct {
	Platform      string
	PlatformLabel string
	ChannelID     string
	StreamerName  string
	Title         string
	ViewerCount   int
	ThumbnailURL  string
	WatchURL      string
	Line          string
	Tags          []string
}

func BuildFeaturedPicks(streams []Stream, favorites []FavoriteRef, rng *rand.Rand) []FeaturedPick {
	if len(streams) == 0 || len(favorites) == 0 {
		return nil
	}
	type key struct {
		platform  Platform
		channelID string
	}
	byChannel := make(map[key]FavoriteRef, len(favorites))
	for _, f := range favorites {
		k := key{platform: f.Platform, channelID: f.ChannelID}
		if _, exists := byChannel[k]; !exists {
			byChannel[k] = f
		}
	}

	var matches []Stream
	for _, s := range streams {
		if _, ok := byChannel[key{platform: s.Platform, channelID: s.ChannelID}]; ok {
			matches = append(matches, s)
		}
	}
	if len(matches) == 0 {
		return nil
	}

	if rng != nil {
		rng.Shuffle(len(matches), func(i, j int) {
			matches[i], matches[j] = matches[j], matches[i]
		})
	} else {
		rand.Shuffle(len(matches), func(i, j int) {
			matches[i], matches[j] = matches[j], matches[i]
		})
	}

	if len(matches) > MaxFeaturedPicks {
		matches = matches[:MaxFeaturedPicks]
	}

	out := make([]FeaturedPick, 0, len(matches))
	for _, s := range matches {
		fav := byChannel[key{platform: s.Platform, channelID: s.ChannelID}]
		line := fav.Category
		if len(s.Tags) > 0 {
			line = s.Tags[0]
		}
		out = append(out, FeaturedPick{
			Platform:      string(s.Platform),
			PlatformLabel: s.Platform.Label(),
			ChannelID:     s.ChannelID,
			StreamerName:  s.StreamerName,
			Title:         s.Title,
			ViewerCount:   s.ViewerCount,
			ThumbnailURL:  s.ThumbnailURL,
			WatchURL:      s.WatchURL,
			Line:          line,
			Tags:          s.Tags,
		})
	}
	return out
}

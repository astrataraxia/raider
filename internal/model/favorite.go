package model

import "time"

type Favorite struct {
	Platform                          Platform
	ChannelID, StreamerName, Category string
	CreatedAtUTC, UpdatedAtUTC        time.Time
}

type FavoriteRef struct {
	Platform            Platform
	ChannelID, Category string
}

type FavoriteView struct {
	Platform     string `json:"platform"`
	ChannelID    string `json:"channelId"`
	StreamerName string `json:"streamerName"`
	Status       string `json:"status"`
	WatchURL     string `json:"watchUrl"`
	ViewerCount  *int   `json:"viewerCount"`
	Category     string `json:"category"`
}

type FeaturedPick struct {
	Platform, PlatformLabel, ChannelID, StreamerName, Title, ThumbnailURL, WatchURL, Line string
	ViewerCount                                                                           int
	Tags                                                                                  []string
}

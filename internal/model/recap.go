package model

import "time"

type ChatDelta struct {
	ChannelID, SenderChannelID string
	DateYMD                    int
	Delta                      int64
}

type ViewerDayCount struct {
	ChannelID string
	DateYMD   int
	Count     int64
}

type SenderFirstSeen struct {
	SenderChannelID string
	FirstSeenYMD    int
}

type ViewerFirstSeenRank struct {
	FirstSeenYMD int
	TotalSenders int
	EarlierCount int
	Found        bool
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

type ChatSender struct {
	SenderChannelID string
	MessageTimeMs   int64
}

type ChzzkUser struct {
	ChannelID, ChannelName string
}

type RecapSession struct {
	ChannelID   string `json:"cid"`
	ChannelName string `json:"name"`
	ExpiresAt   int64  `json:"exp"`
}

const CollectionRunCapacity = 20

type StatusEvent struct {
	At                             time.Time
	Platform, Operation, ErrorKind string
}

type CollectionRun struct {
	At        time.Time
	Platform  Platform
	Streams   int
	Duration  time.Duration
	ErrorKind string
}

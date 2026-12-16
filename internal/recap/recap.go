package recap

import (
	"math"
	"sort"

	"github.com/astrataraxia/raider/internal/store"
)

const (
	AttendanceThreshold    = 0.5
	LoyaltyThreshold       = 0.5
	HopperChannelThreshold = 3
)

type RecapChannel struct {
	ChannelID string
	Name      string
	Count     int64
}

type RecapMonth struct {
	Month string
	Count int64
}

type ViewerRecap struct {
	HomeChannelID      string
	HomeChannelName    string
	HomeShare          float64
	TotalChats         int64
	ActiveChannels     int
	ActiveDays         int
	AttendanceRate     float64
	HasAttendanceBadge bool
	HasLoyaltyBadge    bool
	HasHopperBadge     bool
	HasVeteranBadge    bool
	HomeFirstSeen      string
	LongestStreak      int
	CurrentStreak      int
	Channels           []RecapChannel
	Months             []RecapMonth
	RecentHomeDays     []bool
}

func BuildViewerRecap(
	viewerChannelID string,
	viewerDays []store.ViewerDayCount,
	homeBroadcastDays []string,
	homeFirstSeen []store.SenderFirstSeen,
	channelNames map[string]string,
) ViewerRecap {
	if len(viewerDays) == 0 {
		return ViewerRecap{}
	}

	totals := make(map[string]int64)
	dates := make(map[int]struct{})
	months := make(map[string]int64)
	var total int64

	for _, row := range viewerDays {
		totals[row.ChannelID] += row.Count
		dates[row.DateYMD] = struct{}{}
		if t, ok := ParseYMD(row.DateYMD); ok {
			months[FormatMonthKey(t)] += row.Count
		}
		total += row.Count
	}

	channels := make([]RecapChannel, 0, len(totals))
	for cid, cnt := range totals {
		name := cid
		if n, ok := channelNames[cid]; ok && n != "" {
			name = n
		}
		channels = append(channels, RecapChannel{ChannelID: cid, Name: name, Count: cnt})
	}
	sort.Slice(channels, func(i, j int) bool {
		if channels[i].Count != channels[j].Count {
			return channels[i].Count > channels[j].Count
		}
		return channels[i].ChannelID < channels[j].ChannelID
	})

	home := channels[0]
	var homeShare float64
	if total > 0 {
		homeShare = float64(home.Count) / float64(total)
	}

	chattedHomeDays := make(map[string]struct{})
	for _, row := range viewerDays {
		if row.ChannelID == home.ChannelID {
			if t, ok := ParseYMD(row.DateYMD); ok {
				chattedHomeDays[t.Format("2006-01-02")] = struct{}{}
			}
		}
	}

	var attendanceRate float64
	if len(homeBroadcastDays) > 0 {
		attended := 0
		for _, d := range homeBroadcastDays {
			if _, ok := chattedHomeDays[d]; ok {
				attended++
			}
		}
		attendanceRate = float64(attended) / float64(len(homeBroadcastDays))
	}

	longest, current := calcStreaks(homeBroadcastDays, chattedHomeDays)

	var firstSeenStr string
	for _, fs := range homeFirstSeen {
		if fs.SenderChannelID == viewerChannelID {
			if t, ok := ParseYMD(fs.FirstSeenYMD); ok {
				firstSeenStr = t.Format("2006-01-02")
			}
			break
		}
	}

	monthRows := make([]RecapMonth, 0, len(months))
	for m, cnt := range months {
		monthRows = append(monthRows, RecapMonth{Month: m, Count: cnt})
	}
	sort.Slice(monthRows, func(i, j int) bool {
		return monthRows[i].Month < monthRows[j].Month
	})

	orderedDays := append([]string(nil), homeBroadcastDays...)
	sort.Strings(orderedDays)
	var recent []bool
	if len(orderedDays) > 0 {
		start := 0
		if len(orderedDays) > 7 {
			start = len(orderedDays) - 7
		}
		for _, d := range orderedDays[start:] {
			_, ok := chattedHomeDays[d]
			recent = append(recent, ok)
		}
	}

	return ViewerRecap{
		HomeChannelID:      home.ChannelID,
		HomeChannelName:    home.Name,
		HomeShare:          homeShare,
		TotalChats:         total,
		ActiveChannels:     len(totals),
		ActiveDays:         len(dates),
		AttendanceRate:     attendanceRate,
		HasAttendanceBadge: attendanceRate >= AttendanceThreshold && len(homeBroadcastDays) > 0,
		HasLoyaltyBadge:    homeShare >= LoyaltyThreshold,
		HasHopperBadge:     len(totals) >= HopperChannelThreshold,
		HasVeteranBadge:    isVeteran(viewerChannelID, homeFirstSeen),
		HomeFirstSeen:      firstSeenStr,
		LongestStreak:      longest,
		CurrentStreak:      current,
		Channels:           channels,
		Months:             monthRows,
		RecentHomeDays:     recent,
	}
}

func isVeteran(viewerChannelID string, firstSeen []store.SenderFirstSeen) bool {
	if len(firstSeen) == 0 {
		return false
	}
	ordered := append([]store.SenderFirstSeen(nil), firstSeen...)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].FirstSeenYMD != ordered[j].FirstSeenYMD {
			return ordered[i].FirstSeenYMD < ordered[j].FirstSeenYMD
		}
		return ordered[i].SenderChannelID < ordered[j].SenderChannelID
	})
	cutoff := int(math.Ceil(float64(len(ordered)) * 0.1))
	if cutoff < 1 {
		cutoff = 1
	}
	for i := 0; i < cutoff; i++ {
		if ordered[i].SenderChannelID == viewerChannelID {
			return true
		}
	}
	return false
}

func calcStreaks(broadcastDays []string, chattedDays map[string]struct{}) (longest int, current int) {
	if len(broadcastDays) == 0 {
		return 0, 0
	}
	ordered := append([]string(nil), broadcastDays...)
	sort.Strings(ordered)
	run := 0
	for _, d := range ordered {
		if _, ok := chattedDays[d]; ok {
			run++
			if run > longest {
				longest = run
			}
		} else {
			run = 0
		}
	}
	for i := len(ordered) - 1; i >= 0; i-- {
		if _, ok := chattedDays[ordered[i]]; !ok {
			break
		}
		current++
	}
	return longest, current
}

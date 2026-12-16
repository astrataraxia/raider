package recap

import (
	"fmt"
	"time"
)

var seoulLoc = time.FixedZone("KST", 9*60*60)

func SeoulLocation() *time.Location {
	return seoulLoc
}

func NowSeoul(now time.Time) time.Time {
	return now.In(seoulLoc)
}

func DateYMD(t time.Time) int {
	kst := t.In(seoulLoc)
	return kst.Year()*10000 + int(kst.Month())*100 + kst.Day()
}

func DateKST(t time.Time) string {
	return t.In(seoulLoc).Format("2006-01-02")
}

func ParseYMD(ymd int) (time.Time, bool) {
	if ymd < 10000101 || ymd > 99991231 {
		return time.Time{}, false
	}
	y := ymd / 10000
	m := (ymd / 100) % 100
	d := ymd % 100
	if m < 1 || m > 12 || d < 1 || d > 31 {
		return time.Time{}, false
	}
	return time.Date(y, time.Month(m), d, 0, 0, 0, 0, seoulLoc), true
}

func FormatMonthKey(t time.Time) string {
	return fmt.Sprintf("%04d-%02d", t.Year(), t.Month())
}

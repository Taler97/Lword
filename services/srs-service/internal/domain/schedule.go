package domain

import (
	"strings"
	"time"
	_ "time/tzdata"
)

// ResolveLocation falls back to Asia/Shanghai, then a fixed UTC+8 offset.
func ResolveLocation(name, fallback string) *time.Location {
	for _, cand := range []string{name, fallback, "Asia/Shanghai"} {
		cand = strings.TrimSpace(cand)
		if cand == "" {
			continue
		}
		if loc, err := time.LoadLocation(cand); err == nil {
			return loc
		}
	}
	return time.FixedZone("UTC+08:00", 8*3600)
}

func utc(t time.Time) time.Time { return t.UTC() }

func TodayStartUTC(now time.Time, loc *time.Location) time.Time {
	ln := utc(now).In(loc)
	y, m, d := ln.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, loc).UTC()
}

func TomorrowStartUTC(now time.Time, loc *time.Location) time.Time {
	ln := utc(now).In(loc)
	y, m, d := ln.Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, loc).UTC()
}

func ApplyInterval(reviewed time.Time, intervalDays int, loc *time.Location) time.Time {
	if intervalDays < 1 {
		return TomorrowStartUTC(reviewed, loc)
	}
	return TodayStartUTC(reviewed, loc).AddDate(0, 0, intervalDays)
}

func DegradedNextReview(now time.Time) time.Time { return utc(now).Add(24 * time.Hour) }

func LocalDate(t time.Time, loc *time.Location) string { return utc(t).In(loc).Format("2006-01-02") }

func elapsedDay(t time.Time, loc *time.Location) time.Time {
	return utc(t).In(loc)
}

func ElapsedDays(last time.Time, now time.Time, loc *time.Location) int {
	ln, nn := elapsedDay(last, loc), elapsedDay(now, loc)
	a := time.Date(ln.Year(), ln.Month(), ln.Day(), 0, 0, 0, 0, time.UTC)
	b := time.Date(nn.Year(), nn.Month(), nn.Day(), 0, 0, 0, 0, time.UTC)
	d := int(b.Sub(a) / (24 * time.Hour))
	if d < 0 {
		return 0
	}
	return d
}

func DaysBetween(a, b time.Time, loc *time.Location) int {
	la, lb := elapsedDay(a, loc), elapsedDay(b, loc)
	x := time.Date(la.Year(), la.Month(), la.Day(), 0, 0, 0, 0, time.UTC)
	y := time.Date(lb.Year(), lb.Month(), lb.Day(), 0, 0, 0, 0, time.UTC)
	d := int(y.Sub(x) / (24 * time.Hour))
	if d < 0 {
		return 0
	}
	return d
}

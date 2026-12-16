package domain

import (
	"testing"
	"time"
)

func utcDate(y int, mo time.Month, d, h, mi int) time.Time {
	return time.Date(y, mo, d, h, mi, 0, 0, time.UTC)
}

func shanghai(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestTomorrowStartUTCBoundaries(t *testing.T) {
	cst := shanghai(t)
	cases := []struct{ now, want time.Time }{
		{utcDate(2026, 12, 11, 13, 0), utcDate(2026, 12, 11, 16, 0)},
		{utcDate(2026, 12, 11, 15, 59), utcDate(2026, 12, 11, 16, 0)},
		{utcDate(2026, 12, 11, 16, 30), utcDate(2026, 12, 12, 16, 0)},
		{utcDate(2026, 12, 11, 0, 0), utcDate(2026, 12, 11, 16, 0)},
	}
	for _, tc := range cases {
		if got := TomorrowStartUTC(tc.now, cst); !got.Equal(tc.want) {
			t.Errorf("TomorrowStartUTC(%s)=%s want %s", tc.now, got, tc.want)
		}
	}
	if got := TodayStartUTC(utcDate(2026, 12, 11, 13, 0), cst); !got.Equal(utcDate(2026, 12, 10, 16, 0)) {
		t.Errorf("TodayStartUTC=%s", got)
	}
	got := TomorrowStartUTC(utcDate(2026, 12, 11, 13, 0), cst).In(cst)
	if got.Hour() != 0 || got.Minute() != 0 || got.Second() != 0 || got.Day() != 12 {
		t.Errorf("tomorrow is not local midnight: %s", got)
	}
}

func TestApplyIntervalUsesLocalMidnight(t *testing.T) {
	cst := shanghai(t)
	got := ApplyInterval(utcDate(2026, 12, 11, 13, 0), 7, cst)
	if !got.Equal(utcDate(2026, 12, 17, 16, 0)) {
		t.Fatalf("7-day interval = %s", got)
	}
	morning := ApplyInterval(utcDate(2026, 12, 11, 1, 0), 3, cst)
	evening := ApplyInterval(utcDate(2026, 12, 11, 14, 0), 3, cst)
	if !morning.Equal(evening) || !evening.Equal(utcDate(2026, 12, 13, 16, 0)) {
		t.Fatalf("interval drifted by time of day: %s / %s", morning, evening)
	}
	for _, n := range []int{0, -5} {
		if got := ApplyInterval(utcDate(2026, 12, 11, 13, 0), n, cst); !got.Equal(utcDate(2026, 12, 11, 16, 0)) {
			t.Fatalf("interval %d = %s", n, got)
		}
	}
}

func TestDSTLocalDayBoundaries(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("tzdata unavailable")
	}
	// 2026-03-08 02:00 local skips to 03:00. Midnight of that day is still EST (UTC-5).
	now := time.Date(2026, 3, 8, 16, 0, 0, 0, ny).UTC() // noon local
	if got := TodayStartUTC(now, ny); !got.Equal(utcDate(2026, 3, 8, 5, 0)) {
		t.Fatalf("DST day start = %s", got.UTC())
	}
	// Next midnight is EDT (UTC-4), a 23-hour day.
	if got := TomorrowStartUTC(now, ny); !got.Equal(utcDate(2026, 3, 9, 4, 0)) {
		t.Fatalf("day after DST start = %s", got.UTC())
	}
	// AddDate (not +24h) keeps local midnight for an interval crossing the switch.
	prev := utcDate(2026, 3, 7, 17, 0) // 2026-03-07 12:00 EST
	if got := ApplyInterval(prev, 1, ny); !got.Equal(utcDate(2026, 3, 8, 5, 0)) {
		t.Fatalf("interval across DST = %s", got.UTC())
	}
}

func TestElapsedDaysAndDaysBetween(t *testing.T) {
	cst := shanghai(t)
	if got := ElapsedDays(utcDate(2026, 12, 10, 15, 0), utcDate(2026, 12, 11, 13, 0), cst); got != 1 {
		t.Fatalf("elapsed days=%d", got)
	}
	if got := ElapsedDays(utcDate(2026, 12, 11, 2, 0), utcDate(2026, 12, 11, 13, 0), cst); got != 0 {
		t.Fatalf("same-day elapsed=%d", got)
	}
	if got := DaysBetween(utcDate(2026, 12, 11, 0, 0), utcDate(2026, 12, 18, 0, 0), cst); got != 7 {
		t.Fatalf("days between=%d", got)
	}
	if got := DaysBetween(utcDate(2026, 12, 18, 0, 0), utcDate(2026, 12, 11, 0, 0), cst); got != 0 {
		t.Fatalf("negative should clamp to zero: %d", got)
	}
}

func TestDegradedNextReviewIsAbsolute24Hours(t *testing.T) {
	now := utcDate(2026, 12, 11, 13, 0)
	if got := DegradedNextReview(now); !got.Equal(utcDate(2026, 12, 12, 13, 0)) {
		t.Fatalf("degraded next=%s", got)
	}
	// Unlike normal scheduling this is not localized midnight.
	if !DegradedNextReview(now).Equal(now.Add(24 * time.Hour)) {
		t.Fatal("degraded next must be now+24h")
	}
}

func TestResolveLocation(t *testing.T) {
	if got := ResolveLocation("UTC", "Asia/Shanghai").String(); got != "UTC" {
		t.Fatalf("valid tz=%s", got)
	}
	if got := ResolveLocation("Not/AZone", "UTC").String(); got != "UTC" {
		t.Fatalf("fallback=%s", got)
	}
	if got := ResolveLocation("Not/AZone", "").String(); got != "Asia/Shanghai" {
		t.Fatalf("default=%s", got)
	}
	if got := LocalDate(utcDate(2026, 12, 11, 16, 0), shanghai(t)); got != "2026-12-12" {
		t.Fatalf("local date=%s", got)
	}
}

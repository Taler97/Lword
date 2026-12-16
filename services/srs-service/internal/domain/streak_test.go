package domain

import (
	"testing"
	"time"
)

func day(offset int) time.Time {
	return time.Date(2026, 12, 11+offset, 0, 0, 0, 0, time.UTC)
}

func TestComputeStreak(t *testing.T) {
	today := day(0)
	cases := []struct {
		name             string
		offsets          []int
		current, longest int
	}{
		{"no activity", nil, 0, 0},
		{"only today", []int{0}, 1, 1},
		{"including today", []int{-2, -1, 0}, 3, 3},
		{"today not started still counts yesterday", []int{-3, -2, -1}, 3, 3},
		{"gap breaks current", []int{-10, -3}, 0, 1},
		{"gap after yesterday breaks", []int{-5, -4, -2}, 0, 2},
		{"historical peak", []int{-20, -19, -18, -17, -1, 0}, 2, 4},
		{"duplicates unsorted", []int{0, -1, 0, -1, -2}, 3, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dates := make([]time.Time, 0, len(tc.offsets))
			for _, off := range tc.offsets {
				dates = append(dates, day(off))
			}
			cur, longest := ComputeStreak(dates, today)
			if cur != tc.current || longest != tc.longest {
				t.Fatalf("got (%d,%d) want (%d,%d)", cur, longest, tc.current, tc.longest)
			}
		})
	}
	if !IsActiveToday([]time.Time{day(-1), day(0)}, today) {
		t.Fatal("today should be active")
	}
	if IsActiveToday([]time.Time{day(-1)}, today) {
		t.Fatal("yesterday alone is not active today")
	}
}

func TestComputeStreakUsesUTCRepresentedLocalDates(t *testing.T) {
	// Service converts a timestamp in Asia/Shanghai to date-at-UTC-midnight before
	// calling ComputeStreak, so 2026-12-11T17:00Z (= 12-12 local) belongs to 12-12.
	localDateAtUTC := day(1)
	cur, longest := ComputeStreak([]time.Time{localDateAtUTC}, day(1))
	if cur != 1 || longest != 1 {
		t.Fatalf("local-day boundary got (%d,%d)", cur, longest)
	}
}

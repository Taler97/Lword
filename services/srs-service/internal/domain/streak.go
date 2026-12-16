package domain

import (
	"sort"
	"time"
)

func ComputeStreak(dates []time.Time, today time.Time) (current, longest int) {
	set := map[int64]bool{}
	for _, d := range dates {
		set[dayNum(d)] = true
	}
	if len(set) == 0 {
		return 0, 0
	}
	tn := dayNum(today)
	if set[tn] {
		for d := tn; set[d]; d-- {
			current++
		}
	} else if set[tn-1] {
		for d := tn - 1; set[d]; d-- {
			current++
		}
	}
	keys := make([]int64, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	run := 0
	var prev int64
	first := true
	for _, d := range keys {
		if !first && d == prev+1 {
			run++
		} else {
			run = 1
		}
		if run > longest {
			longest = run
		}
		prev = d
		first = false
	}
	return current, longest
}

func dayNum(t time.Time) int64 { return t.Unix() / 86400 }

func IsActiveToday(dates []time.Time, today time.Time) bool {
	for _, d := range dates {
		if dayNum(d) == dayNum(today) {
			return true
		}
	}
	return false
}

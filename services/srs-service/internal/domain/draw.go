package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
)

var Bands = []int{1, 2, 3}
var BandWeights = map[int]int{1: 5, 2: 3, 3: 2}

type DrawResult struct {
	WordIDs   []string
	PerBand   map[int]int
	Desired   map[int]int
	Shortage  int
	PoolSizes map[int]int
}

func LargestRemainder(total int, weights map[int]int) map[int]int {
	out := make(map[int]int, len(weights))
	for k := range weights {
		out[k] = 0
	}
	if total <= 0 || len(weights) == 0 {
		return out
	}
	sum := 0
	for _, w := range weights {
		sum += w
	}
	if sum <= 0 {
		min := 0
		first := true
		for k := range weights {
			if first || k < min {
				min = k
			}
			first = false
		}
		out[min] = total
		return out
	}
	rem := total
	type r struct{ k, rem int }
	order := make([]r, 0, len(weights))
	for k, w := range weights {
		num := total * w
		out[k] = num / sum
		rem -= num / sum
		order = append(order, r{k, num % sum})
	}
	sort.Slice(order, func(i, j int) bool {
		if order[i].rem != order[j].rem {
			return order[i].rem > order[j].rem
		}
		return order[i].k < order[j].k
	})
	for i := 0; i < rem && i < len(order); i++ {
		out[order[i].k]++
	}
	return out
}

func Allocate(n int, poolSizes map[int]int) map[int]int {
	caps := map[int]int{}
	alloc := map[int]int{}
	for _, b := range Bands {
		caps[b] = poolSizes[b]
		if caps[b] < 0 {
			caps[b] = 0
		}
		alloc[b] = 0
	}
	if n <= 0 {
		return alloc
	}
	desired := LargestRemainder(n, BandWeights)
	used := 0
	for _, b := range Bands {
		alloc[b] = min(desired[b], caps[b])
		used += alloc[b]
	}
	shortage := n - used
	for shortage > 0 {
		room := map[int]int{}
		for _, b := range Bands {
			if caps[b]-alloc[b] > 0 {
				room[b] = caps[b] - alloc[b]
			}
		}
		if len(room) == 0 {
			break
		}
		extra := LargestRemainder(shortage, room)
		progressed := false
		for _, b := range Bands {
			add, ok := extra[b]
			if !ok {
				continue
			}
			take := min(add, room[b])
			if take > 0 {
				alloc[b] += take
				shortage -= take
				progressed = true
			}
		}
		if !progressed {
			break
		}
	}
	return alloc
}

func hashRank(seed, id string) string {
	s := sha256.Sum256([]byte(seed + "|" + id))
	return hex.EncodeToString(s[:])
}

// Draw picks records from frequency pools using a language-independent
// deterministic ranking rather than Python's random.sample. The seed is
// built by the caller from user, local date and book.
func Draw(pools map[int][]string, n int, seed string) DrawResult {
	sizes := map[int]int{}
	for _, b := range Bands {
		sizes[b] = len(pools[b])
	}
	desired := LargestRemainder(n, BandWeights)
	alloc := Allocate(n, sizes)
	picked := make([]string, 0, n)
	for _, b := range Bands {
		k := alloc[b]
		if k <= 0 {
			continue
		}
		pool := append([]string(nil), pools[b]...)
		sort.Slice(pool, func(i, j int) bool {
			hi, hj := hashRank(seed, pool[i]), hashRank(seed, pool[j])
			if hi != hj {
				return hi < hj
			}
			return pool[i] < pool[j]
		})
		if k > len(pool) {
			k = len(pool)
		}
		picked = append(picked, pool[:k]...)
	}
	sort.Slice(picked, func(i, j int) bool {
		hi, hj := hashRank(seed+"|order", picked[i]), hashRank(seed+"|order", picked[j])
		if hi != hj {
			return hi < hj
		}
		return picked[i] < picked[j]
	})
	shortage := n - len(picked)
	if shortage < 0 {
		shortage = 0
	}
	return DrawResult{WordIDs: picked, PerBand: alloc, Desired: desired, Shortage: shortage, PoolSizes: sizes}
}

func PickBand(b int) int {
	if b >= 1 && b <= 3 {
		return b
	}
	return 2
}

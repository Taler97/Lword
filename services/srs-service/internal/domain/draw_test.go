package domain

import (
	"reflect"
	"sort"
	"testing"
)

func TestLargestRemainder(t *testing.T) {
	for n := 0; n <= 200; n++ {
		got := LargestRemainder(n, BandWeights)
		sum := 0
		for _, v := range got {
			sum += v
		}
		if sum != n {
			t.Fatalf("n=%d sum=%d got=%v", n, sum, got)
		}
	}
	if got := LargestRemainder(100, BandWeights); !reflect.DeepEqual(got, map[int]int{1: 50, 2: 30, 3: 20}) {
		t.Fatalf("5:3:2 mismatch: %v", got)
	}
	if got := LargestRemainder(3, BandWeights); !reflect.DeepEqual(got, map[int]int{1: 1, 2: 1, 3: 1}) {
		t.Fatalf("remainder tie-break mismatch: %v", got)
	}
	for _, n := range []int{0, -1} {
		if got := LargestRemainder(n, BandWeights); got[1]+got[2]+got[3] != 0 {
			t.Fatalf("n=%d should allocate zero: %v", n, got)
		}
	}
	if got := LargestRemainder(4, map[int]int{}); len(got) != 0 {
		t.Fatalf("empty weights: %v", got)
	}
	if got := LargestRemainder(4, map[int]int{1: 0, 2: 0}); got[1]+got[2] != 4 {
		t.Fatalf("zero weights should not lose total: %v", got)
	}
}

func TestAllocate(t *testing.T) {
	cases := []struct {
		name string
		n    int
		pool map[int]int
		want map[int]int
	}{
		{"full pools use 5:3:2", 100, map[int]int{1: 1000, 2: 1000, 3: 1000}, map[int]int{1: 50, 2: 30, 3: 20}},
		{"low band shortage spills", 10, map[int]int{1: 0, 2: 10, 3: 10}, map[int]int{1: 0, 2: 5, 3: 5}},
		{"single band carries all", 10, map[int]int{1: 3}, map[int]int{1: 3, 2: 0, 3: 0}},
		{"exhausted pools do not invent words", 10, map[int]int{1: 2, 2: 1}, map[int]int{1: 2, 2: 1, 3: 0}},
		{"zero request", 0, map[int]int{1: 100, 2: 100, 3: 100}, map[int]int{1: 0, 2: 0, 3: 0}},
		{"negative pool sizes clamp", 6, map[int]int{1: -2, 2: 100, 3: 100}, map[int]int{1: 0, 2: 3, 3: 3}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Allocate(tc.n, tc.pool); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v want %v", got, tc.want)
			}
		})
	}
	for n := 0; n <= 60; n++ {
		for _, p1 := range []int{0, 1, 7, 100} {
			pool := map[int]int{1: p1, 2: 5, 3: 100}
			got := Allocate(n, pool)
			for _, b := range Bands {
				if got[b] < 0 || got[b] > pool[b] {
					t.Fatalf("n=%d band=%d alloc=%d pool=%d", n, b, got[b], pool[b])
				}
			}
		}
	}
}

func TestDrawDeterministicAndBounded(t *testing.T) {
	pools := map[int][]string{}
	for b := 1; b <= 3; b++ {
		for i := 0; i < 40; i++ {
			pools[b] = append(pools[b], string(rune('a'+b-1))+string(rune('a'+i/26))+string(rune('a'+i%26)))
		}
	}
	a := Draw(pools, 10, "42|2026-12-16|b_foo")
	b := Draw(pools, 10, "42|2026-12-16|b_foo")
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("same seed should replay exactly: %#v vs %#v", a, b)
	}
	if len(a.WordIDs) != 10 || a.Shortage != 0 {
		t.Fatalf("count=%d shortage=%d", len(a.WordIDs), a.Shortage)
	}
	if !reflect.DeepEqual(a.PerBand, map[int]int{1: 5, 2: 3, 3: 2}) {
		t.Fatalf("per band = %v", a.PerBand)
	}
	seen := map[string]bool{}
	for _, id := range a.WordIDs {
		if seen[id] {
			t.Fatalf("duplicate %s", id)
		}
		seen[id] = true
	}
	changed := false
	for _, seed := range []string{"43|2026-12-16|b_foo", "42|2026-12-17|b_foo", "42|2026-12-16|b_bar"} {
		c := Draw(pools, 10, seed)
		if !reflect.DeepEqual(a.WordIDs, c.WordIDs) {
			changed = true
		}
	}
	if !changed {
		t.Fatal("different user/date/book seeds should be isolated")
	}
	// Input slice ordering must not influence result.
	for b := range pools {
		rev := append([]string(nil), pools[b]...)
		sort.Sort(sort.Reverse(sort.StringSlice(rev)))
		saved := pools[b]
		pools[b] = rev
		d := Draw(pools, 10, "42|2026-12-16|b_foo")
		pools[b] = saved
		if !reflect.DeepEqual(a.WordIDs, d.WordIDs) {
			t.Fatalf("band %d input order changed draw", b)
		}
	}
}

func TestDrawShortageAndEmptyPools(t *testing.T) {
	got := Draw(map[int][]string{1: {"w_00000001", "w_00000002"}, 2: {"w_00000003"}}, 10, "seed")
	if len(got.WordIDs) != 3 || got.Shortage != 7 {
		t.Fatalf("count=%d shortage=%d", len(got.WordIDs), got.Shortage)
	}
	if !reflect.DeepEqual(got.PerBand, map[int]int{1: 2, 2: 1, 3: 0}) {
		t.Fatalf("alloc=%v", got.PerBand)
	}
	empty := Draw(nil, 10, "seed")
	if len(empty.WordIDs) != 0 || empty.Shortage != 10 {
		t.Fatalf("empty draw=%+v", empty)
	}
	if got := Draw(nil, 0, "seed"); got.Shortage != 0 {
		t.Fatalf("zero draw shortage=%d", got.Shortage)
	}
}

func TestBandAndUIDValidation(t *testing.T) {
	if PickBand(1) != 1 || PickBand(2) != 2 || PickBand(3) != 3 {
		t.Fatal("valid bands changed")
	}
	for _, b := range []int{-1, 0, 4, 99} {
		if PickBand(b) != 2 {
			t.Fatalf("invalid band %d not defaulted to 2", b)
		}
	}
	for _, id := range []string{"w_00000000", "w_12345678", "w_00000042"} {
		if !ValidWordUID(id) {
			t.Fatalf("valid word rejected: %q", id)
		}
	}
	for _, id := range []string{"", "w_123", "w_123456789", "42", "u_00000042", "w_1234567x"} {
		if ValidWordUID(id) {
			t.Fatalf("invalid word accepted: %q", id)
		}
	}
	if !ValidBookUID("b_cet4") || ValidBookUID("cet4") || ValidBookUID("b_") {
		t.Fatal("book uid validation mismatch")
	}
}

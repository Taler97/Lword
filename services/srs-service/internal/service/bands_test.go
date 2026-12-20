package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/Taler97/retain-the-word/services/srs-service/internal/auth"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/clients"
	"github.com/Taler97/retain-the-word/services/srs-service/internal/domain"
)

type bandEquivFixture struct {
	ids       []string
	bands     map[string]*int // missing IDs are absent; nil value is a present NULL band
	nullCount int
	missCount int
}

func newBandEquivFixture() bandEquivFixture {
	f := bandEquivFixture{bands: map[string]*int{}}
	for i := 1; i <= 120; i++ {
		id := fmt.Sprintf("w_%08d", i)
		f.ids = append(f.ids, id)
		var band *int
		switch i % 12 {
		case 0, 1, 2, 10:
			v := 1
			band = &v
		case 3, 4, 11:
			v := 2
			band = &v
		case 5:
			v := 3
			band = &v
		case 6:
			f.bands[id] = nil
			f.nullCount++
			continue
		case 7:
			f.missCount++
			continue
		case 8:
			v := 0
			band = &v
		case 9:
			v := 99
			band = &v
		}
		f.bands[id] = band
	}
	return f
}

// bandEquivServer implements the old detail batch and the new narrow batch from the
// same fixture, so both SRS mapping paths see exactly the same word facts.
func newBandEquivClient(t *testing.T, bands map[string]*int) (*clients.Client, *int, *int) {
	t.Helper()
	oldCalls, narrowCalls := 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth/token":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "message": "ok", "data": map[string]any{"access_token": "test-token", "expires_in": 900}})
		case "/words/internal/batch", "/words/internal/freq-bands":
			var body struct {
				WordIDs []string `json:"word_ids"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			items := make([]map[string]any, 0, len(body.WordIDs))
			missing := make([]string, 0)
			for _, id := range body.WordIDs {
				band, ok := bands[id]
				if !ok {
					missing = append(missing, id)
					continue
				}
				item := map[string]any{"word_id": id, "freq_band": band}
				if r.URL.Path == "/words/internal/batch" {
					item["lemma"] = "fixture " + id
					item["freq_rank"] = 123
				}
				items = append(items, item)
			}
			if r.URL.Path == "/words/internal/batch" {
				oldCalls++
			} else {
				narrowCalls++
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "message": "ok", "data": map[string]any{"items": items, "missing": missing}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c := clients.New("http://user.invalid", srv.URL, "http://train.invalid", auth.NewTokenClient(srv.URL+"/auth/token", "srs-test", "secret"))
	return c, &oldCalls, &narrowCalls
}

func legacyBandsForTest(t *testing.T, c *clients.Client, ids []string) map[string]int {
	t.Helper()
	words, err := c.BatchWords(context.Background(), ids)
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]int, len(ids))
	for _, id := range ids {
		band := 2
		if w, ok := words[id]; ok && w.FreqBand != nil {
			band = domain.PickBand(*w.FreqBand)
		}
		out[id] = band
	}
	return out
}

func bandPoolsForTest(ids []string, bands map[string]int) map[int][]string {
	pools := map[int][]string{1: {}, 2: {}, 3: {}}
	for _, id := range ids {
		band := domain.PickBand(bands[id])
		pools[band] = append(pools[band], id)
	}
	return pools
}

func TestBandsForMatchesLegacyBatchWordsAndDrawOrder(t *testing.T) {
	f := newBandEquivFixture()
	c, oldCalls, narrowCalls := newBandEquivClient(t, f.bands)
	var logs bytes.Buffer
	s := &Service{Clients: c, Log: slog.New(slog.NewJSONHandler(&logs, nil))}
	got, err := s.bandsFor(context.Background(), f.ids)
	if err != nil {
		t.Fatal(err)
	}
	if *oldCalls != 0 || *narrowCalls == 0 {
		t.Fatalf("bandsFor called old=%d, narrow=%d; want only the narrow endpoint", *oldCalls, *narrowCalls)
	}
	legacy := legacyBandsForTest(t, c, f.ids)
	if !reflect.DeepEqual(got, legacy) {
		t.Fatalf("new and legacy bands differ: new=%v legacy=%v", got, legacy)
	}
	want := map[string]int{"w_00000001": 1, "w_00000003": 2, "w_00000005": 3, "w_00000006": 2, "w_00000007": 2, "w_00000008": 2, "w_00000009": 2}
	for id, band := range want {
		if got[id] != band || legacy[id] != band {
			t.Fatalf("band for %s = new:%d legacy:%d, want %d (fixture covers 1/2/3, NULL, missing, 0, 99)", id, got[id], legacy[id], band)
		}
	}
	newPools := bandPoolsForTest(f.ids, got)
	legacyPools := bandPoolsForTest(f.ids, legacy)
	if !reflect.DeepEqual(newPools, legacyPools) {
		t.Fatalf("Draw pools differ: new=%v legacy=%v", newPools, legacyPools)
	}
	seeds := []string{
		"900001|2026-12-20|b_cet4|study-v2",
		"900002|2026-12-20|b_cet4|study-v2",
		"900003|2026-12-21|b_cet4|study-v2",
		"901000|2027-01-01|b_cet6|study-v2",
	}
	for _, seed := range seeds {
		newDraw := domain.Draw(newPools, 20, seed)
		td := domain.Draw(legacyPools, 20, seed)
		if !reflect.DeepEqual(newDraw, td) {
			t.Fatalf("Draw(seed=%q) differs: new=%+v legacy=%+v", seed, newDraw, td)
		}
		if len(newDraw.WordIDs) != 20 || newDraw.Shortage != 0 {
			t.Fatalf("fixture Draw(seed=%q) = %d words, shortage %d; want a full draw", seed, len(newDraw.WordIDs), newDraw.Shortage)
		}
	}
	var entry map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(logs.Bytes()), &entry); err != nil {
		t.Fatalf("warning log: %v (%q)", err, logs.String())
	}
	if int(entry["missing"].(float64)) != f.nullCount+f.missCount {
		t.Fatalf("warning missing count = %v, want %d (NULL %d + missing %d; out-of-range is not missing)", entry["missing"], f.nullCount+f.missCount, f.nullCount, f.missCount)
	}
	if !strings.Contains(fmt.Sprint(entry["msg"]), "word frequency band unavailable") {
		t.Fatalf("warning message = %v", entry["msg"])
	}
}

func TestBandsForPropagatesNarrowBatchFailureWithoutFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth/token":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "message": "ok", "data": map[string]any{"access_token": "test-token", "expires_in": 900}})
		case "/words/internal/freq-bands":
			http.Error(w, "word unavailable", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c := clients.New("http://user.invalid", srv.URL, "http://train.invalid", auth.NewTokenClient(srv.URL+"/auth/token", "srs-test", "secret"))
	var logs bytes.Buffer
	s := &Service{Clients: c, Log: slog.New(slog.NewJSONHandler(&logs, nil))}
	got, err := s.bandsFor(context.Background(), []string{"w_00000001", "w_00000002"})
	if err == nil || got != nil {
		t.Fatalf("bandsFor = %#v, %v; want nil map and propagated error", got, err)
	}
	if logs.Len() != 0 {
		t.Fatalf("failure must not emit a silent band-2 fallback warning: %s", logs.String())
	}
}

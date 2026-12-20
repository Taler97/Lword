package clients

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/Taler97/retain-the-word/services/srs-service/internal/auth"
)

func newWordBandsTestClient(t *testing.T, bandsHandler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/token" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0, "message": "ok",
				"data": map[string]any{"access_token": "test-token", "expires_in": 900},
			})
			return
		}
		if r.URL.Path != "/words/internal/freq-bands" {
			http.NotFound(w, r)
			return
		}
		bandsHandler(w, r)
	}))
	t.Cleanup(srv.Close)
	return New("http://user.invalid", srv.URL, "http://train.invalid", auth.NewTokenClient(srv.URL+"/auth/token", "srs-test", "secret"))
}

func writeTestBands(w http.ResponseWriter, items []map[string]any, missing []string) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"code": 0, "message": "ok",
		"data": map[string]any{"items": items, "missing": missing},
	})
}

func TestBatchWordBandsDeduplicatesAndDistinguishesNullFromMissing(t *testing.T) {
	var mu sync.Mutex
	var requests [][]string
	c := newWordBandsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			WordIDs []string `json:"word_ids"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		requests = append(requests, append([]string(nil), body.WordIDs...))
		mu.Unlock()
		items := []map[string]any{
			{"word_id": "w_00000002", "freq_band": 2},
			{"word_id": "w_00000001", "freq_band": 1},
			{"word_id": "w_00000003", "freq_band": nil},
		}
		writeTestBands(w, items, []string{"w_00000004"})
	})
	got, err := c.BatchWordBands(context.Background(), []string{"w_00000001", "w_00000002", "w_00000003", "w_00000004", "w_00000001", "w_00000003"})
	if err != nil {
		t.Fatal(err)
	}
	if len(requests) != 1 || !reflect.DeepEqual(requests[0], []string{"w_00000001", "w_00000002", "w_00000003", "w_00000004"}) {
		t.Fatalf("requests = %#v, want one request in first-appearance order", requests)
	}
	if got["w_00000001"] == nil || *got["w_00000001"] != 1 || got["w_00000002"] == nil || *got["w_00000002"] != 2 {
		t.Fatalf("bands = %#v, want band 1 and 2", got)
	}
	if band, ok := got["w_00000003"]; !ok || band != nil {
		t.Fatalf("null band = present:%v value:%v, want present nil", ok, band)
	}
	if _, ok := got["w_00000004"]; ok {
		t.Fatal("missing word must not have a map entry")
	}
	if len(got) != 3 {
		t.Fatalf("len(bands) = %d, want 3", len(got))
	}
}

func TestBatchWordBandsChunksAtBoundary(t *testing.T) {
	ids := make([]string, 0, 4098)
	for i := 0; i <= 4096; i++ {
		ids = append(ids, fmt.Sprintf("w_%08d", i))
	}
	ids = append(ids, ids[0]) // duplicate must not consume a chunk slot
	var mu sync.Mutex
	var chunks [][]string
	var rawSizes []int
	c := newWordBandsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
			return
		}
		var body struct {
			WordIDs []string `json:"word_ids"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		chunks = append(chunks, append([]string(nil), body.WordIDs...))
		rawSizes = append(rawSizes, len(raw))
		mu.Unlock()
		items := make([]map[string]any, 0, len(body.WordIDs))
		missing := make([]string, 0)
		for _, id := range body.WordIDs {
			if id == "w_00004096" {
				missing = append(missing, id)
				continue
			}
			band := any(1)
			switch id {
			case "w_00000001":
				band = 2
			case "w_00000002":
				band = 3
			case "w_00000003":
				band = nil
			}
			items = append(items, map[string]any{"word_id": id, "freq_band": band})
		}
		writeTestBands(w, items, missing)
	})
	got, err := c.BatchWordBands(context.Background(), ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 2 || len(chunks[0]) != 4096 || len(chunks[1]) != 1 {
		t.Fatalf("chunk sizes = %v, want [4096 1]", []int{lenOf(chunks, 0), lenOf(chunks, 1)})
	}
	if chunks[1][0] != "w_00004096" {
		t.Fatalf("second chunk = %v, want the 4097th unique id", chunks[1])
	}
	if len(rawSizes) != 2 || rawSizes[0] > 64*1024 {
		t.Fatalf("raw chunk byte sizes = %v, want first chunk below 64 KiB", rawSizes)
	}
	if len(got) != 4096 {
		t.Fatalf("len(map) = %d, want 4096 (4097 unique minus 1 missing)", len(got))
	}
	if band, ok := got["w_00000003"]; !ok || band != nil {
		t.Fatalf("w_00000003 null band = present:%v value:%v, want present nil", ok, band)
	}
	if band := got["w_00000001"]; band == nil || *band != 2 {
		t.Fatalf("w_00000001 band = %v, want 2", band)
	}
	if _, ok := got["w_00004096"]; ok {
		t.Fatal("missing id after chunk boundary must not have a map entry")
	}
}

func lenOf(chunks [][]string, i int) int {
	if i >= len(chunks) {
		return -1
	}
	return len(chunks[i])
}

func TestBatchWordBandsEmptyInputDoesNotCallWordService(t *testing.T) {
	c := newWordBandsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("word service must not be called for empty input")
	})
	got, err := c.BatchWordBands(context.Background(), nil)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("empty input = %#v, %v; want non-nil empty map and nil error", got, err)
	}
}

func TestBatchWordBandsRejectsInvalidResponses(t *testing.T) {
	cases := []struct {
		name     string
		response string
		want     string
	}{
		{name: "neither item nor missing", response: `{"code":0,"message":"ok","data":{"items":[],"missing":[]}}`, want: "neither item nor missing"},
		{name: "duplicate item", response: `{"code":0,"message":"ok","data":{"items":[{"word_id":"w_00000001","freq_band":1},{"word_id":"w_00000001","freq_band":1}],"missing":[]}}`, want: "unexpected or duplicate item"},
		{name: "item and missing", response: `{"code":0,"message":"ok","data":{"items":[{"word_id":"w_00000001","freq_band":null}],"missing":["w_00000001"]}}`, want: "unexpected or duplicate missing id"},
		{name: "unknown missing", response: `{"code":0,"message":"ok","data":{"items":[{"word_id":"w_00000001","freq_band":1}],"missing":["w_00000002"]}}`, want: "unexpected or duplicate missing id"},
		{name: "unknown item", response: `{"code":0,"message":"ok","data":{"items":[{"word_id":"w_00000001","freq_band":1},{"word_id":"w_00000002","freq_band":1}],"missing":[]}}`, want: "unexpected or duplicate item"},
		{name: "invalid band type", response: `{"code":0,"message":"ok","data":{"items":[{"word_id":"w_00000001","freq_band":"one"}],"missing":[]}}`, want: "invalid data"},
		{name: "missing data", response: `{"code":0,"message":"ok","data":null}`, want: "missing data"},
		{name: "http 500", response: "word unavailable", want: "word unavailable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newWordBandsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				if tc.name == "http 500" {
					http.Error(w, tc.response, http.StatusInternalServerError)
					return
				}
				_, _ = io.WriteString(w, tc.response)
			})
			got, err := c.BatchWordBands(context.Background(), []string{"w_00000001"})
			if err == nil || got != nil {
				t.Fatalf("got = %#v, err = %v; want nil map and error", got, err)
			}
			var dep *DependencyError
			if !errors.As(err, &dep) || dep.Service != "word-service" {
				t.Fatalf("error = %T %v, want word-service DependencyError", err, err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}

func TestBatchWordBandsFailsWholeCallWhenLaterChunkFails(t *testing.T) {
	ids := make([]string, 4097)
	for i := range ids {
		ids[i] = fmt.Sprintf("w_%08d", i)
	}
	var mu sync.Mutex
	calls := 0
	c := newWordBandsTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			WordIDs []string `json:"word_ids"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		calls++
		call := calls
		mu.Unlock()
		if call == 2 {
			writeTestBands(w, []map[string]any{}, []string{})
			return
		}
		items := make([]map[string]any, 0, len(body.WordIDs))
		for _, id := range body.WordIDs {
			items = append(items, map[string]any{"word_id": id, "freq_band": 1})
		}
		writeTestBands(w, items, []string{})
	})
	got, err := c.BatchWordBands(context.Background(), ids)
	if err == nil || got != nil || !strings.Contains(err.Error(), "neither item nor missing") {
		t.Fatalf("got = %#v, err = %v; want nil map and later-chunk completeness error", got, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
}

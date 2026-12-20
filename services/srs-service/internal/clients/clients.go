// Package clients contains the HTTP adapters to user, word, train and auth services.
package clients

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Taler97/retain-the-word/services/srs-service/internal/auth"
)

type Client struct {
	UserBase, WordBase, TrainBase string
	HTTP                          *http.Client
	Tokens                        *auth.TokenClient
	TrainTimeout                  time.Duration
	TrainRetries                  int
}

func New(userBase, wordBase, trainBase string, tokens *auth.TokenClient) *Client {
	return &Client{UserBase: strings.TrimRight(userBase, "/"), WordBase: strings.TrimRight(wordBase, "/"), TrainBase: strings.TrimRight(trainBase, "/"), HTTP: &http.Client{Timeout: 8 * time.Second}, Tokens: tokens, TrainTimeout: 300 * time.Millisecond, TrainRetries: 1}
}

type DependencyError struct {
	Service string
	Status  int
	Message string
}

func (e *DependencyError) Error() string {
	if e.Status != 0 {
		return fmt.Sprintf("%s unavailable (http %d): %s", e.Service, e.Status, e.Message)
	}
	return fmt.Sprintf("%s unavailable: %s", e.Service, e.Message)
}

type envelope struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

// callService adds a service token, refreshes it once on 401, and decodes the envelope.
func (c *Client) callService(ctx context.Context, service, method, target string, body any, out any) error {
	tok, err := c.Tokens.Token(ctx)
	if err != nil {
		return &DependencyError{Service: service, Message: err.Error()}
	}
	for attempt := 0; attempt < 2; attempt++ {
		var rd io.Reader
		var payload []byte
		if body != nil {
			payload, err = json.Marshal(body)
			if err != nil {
				return err
			}
			rd = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, target, rd)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := c.HTTP.Do(req)
		if err != nil {
			return &DependencyError{Service: service, Message: err.Error()}
		}
		if resp.StatusCode == 401 && attempt == 0 {
			resp.Body.Close()
			c.Tokens.Invalidate(tok)
			tok, err = c.Tokens.Token(ctx)
			if err != nil {
				return &DependencyError{Service: service, Message: err.Error()}
			}
			continue
		}
		pay, rerr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		resp.Body.Close()
		if rerr != nil {
			return &DependencyError{Service: service, Status: resp.StatusCode, Message: rerr.Error()}
		}
		if resp.StatusCode != 200 {
			var e envelope
			_ = json.Unmarshal(pay, &e)
			msg := e.Message
			if msg == "" {
				msg = strings.TrimSpace(string(pay))
				if len(msg) > 200 {
					msg = msg[:200]
				}
			}
			return &DependencyError{Service: service, Status: resp.StatusCode, Message: msg}
		}
		var env envelope
		if err := json.Unmarshal(pay, &env); err != nil {
			return &DependencyError{Service: service, Status: 200, Message: "invalid json envelope"}
		}
		if env.Code != 0 {
			return &DependencyError{Service: service, Status: 200, Message: env.Message}
		}
		if out != nil {
			if len(env.Data) == 0 || string(env.Data) == "null" {
				return &DependencyError{Service: service, Message: "missing data"}
			}
			if err := json.Unmarshal(env.Data, out); err != nil {
				return &DependencyError{Service: service, Message: "invalid data: " + err.Error()}
			}
		}
		return nil
	}
	return &DependencyError{Service: service, Message: "too many retries"}
}

type Settings struct {
	DailyRememberLimit *int    `json:"daily_remember_limit"`
	CurrentBookUID     *string `json:"current_book_uid"`
	HintEnabled        *bool   `json:"hint_enabled"`
	FSRSModelKind      *string `json:"fsrs_model_kind"`
}

func (c *Client) Settings(ctx context.Context, userID int64) (Settings, error) {
	var s Settings
	path := c.UserBase + "/users/internal/settings/" + strconv.FormatInt(userID, 10)
	if err := c.callService(ctx, "user-service", http.MethodGet, path, nil, &s); err != nil {
		return s, err
	}
	return s, nil
}

func (c *Client) SetCurrentBook(ctx context.Context, userToken, bookUID string) error {
	body, _ := json.Marshal(map[string]string{"current_book_uid": bookUID})
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.UserBase+"/users/me/settings", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+userToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return &DependencyError{Service: "user-service", Message: err.Error()}
	}
	defer resp.Body.Close()
	pay, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var env envelope
	if json.Unmarshal(pay, &env) == nil && resp.StatusCode == 200 && env.Code == 0 {
		return nil
	}
	if env.Message == "" {
		env.Message = strings.TrimSpace(string(pay))
	}
	return &DependencyError{Service: "user-service", Status: resp.StatusCode, Message: env.Message}
}

type Word struct {
	WordID     string  `json:"word_id"`
	Lemma      string  `json:"lemma"`
	PhoneticUK *string `json:"phonetic_uk"`
	PhoneticUS *string `json:"phonetic_us"`
	Pos        *string `json:"pos"`
	GlossZh    *string `json:"gloss_zh"`
	FreqBand   *int    `json:"freq_band"`
	FreqRank   *int    `json:"freq_rank"`
}
type wordBatchData struct {
	Items   []Word   `json:"items"`
	Missing []string `json:"missing"`
}

type wordBandItem struct {
	WordID   string `json:"word_id"`
	FreqBand *int   `json:"freq_band"`
}

type wordBandsData struct {
	Items   []wordBandItem `json:"items"`
	Missing []string       `json:"missing"`
}

const wordBandsBatchLimit = 4096

func invalidWordBandsPayload(reason string) error {
	return &DependencyError{Service: "word-service", Status: 200, Message: "invalid freq-bands payload: " + reason}
}

// BatchWordBands reads only word_uid and freq_band for the study-entry band pools.
// The returned map distinguishes a present word with freq_band=NULL (key exists,
// value nil) from a missing word (key absent). Input order is irrelevant to the map,
// but each request chunk is deduplicated and sent in first-appearance order.
func (c *Client) BatchWordBands(ctx context.Context, ids []string) (map[string]*int, error) {
	all := make(map[string]*int, len(ids))
	seen := make(map[string]bool, len(ids))
	pending := make([]string, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			pending = append(pending, id)
		}
	}
	for len(pending) > 0 {
		n := len(pending)
		if n > wordBandsBatchLimit {
			n = wordBandsBatchLimit
		}
		chunk := pending[:n]
		pending = pending[n:]
		var data wordBandsData
		if err := c.callService(ctx, "word-service", http.MethodPost, c.WordBase+"/words/internal/freq-bands", map[string]any{"word_ids": chunk}, &data); err != nil {
			return nil, err
		}
		requested := make(map[string]bool, len(chunk))
		for _, id := range chunk {
			requested[id] = true
		}
		answered := make(map[string]bool, len(chunk))
		for _, item := range data.Items {
			if !requested[item.WordID] || answered[item.WordID] {
				return nil, invalidWordBandsPayload("unexpected or duplicate item")
			}
			answered[item.WordID] = true
			band := item.FreqBand
			if band != nil {
				v := *band
				band = &v
			}
			all[item.WordID] = band
		}
		for _, id := range data.Missing {
			if !requested[id] || answered[id] {
				return nil, invalidWordBandsPayload("unexpected or duplicate missing id")
			}
			answered[id] = true
		}
		for _, id := range chunk {
			if !answered[id] {
				return nil, invalidWordBandsPayload("requested id was neither item nor missing")
			}
		}
	}
	return all, nil
}

// BatchWords fetches word details in chunks of at most 100 (the word-service contract limit).
func (c *Client) BatchWords(ctx context.Context, ids []string) (map[string]Word, error) {
	all := map[string]Word{}
	seen := map[string]bool{}
	pending := make([]string, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			pending = append(pending, id)
		}
	}
	for len(pending) > 0 {
		n := len(pending)
		if n > 100 {
			n = 100
		}
		chunk := pending[:n]
		pending = pending[n:]
		var data wordBatchData
		if err := c.callService(ctx, "word-service", http.MethodPost, c.WordBase+"/words/internal/batch", map[string]any{"word_ids": chunk}, &data); err != nil {
			return nil, err
		}
		for _, w := range data.Items {
			all[w.WordID] = w
		}
	}
	return all, nil
}

type ComputeRequest struct {
	UserID      int64    `json:"user_id"`
	WordID      string   `json:"word_id"`
	Rating      string   `json:"rating"`
	HintLevel   string   `json:"hint_level,omitempty"`
	ElapsedDays *int     `json:"elapsed_days"`
	Stability   *float64 `json:"stability"`
	Difficulty  *float64 `json:"difficulty"`
	ReviewedAt  string   `json:"reviewed_at,omitempty"`
}

type ComputeResult struct {
	NextIntervalDays int      `json:"next_interval_days"`
	NewStability     float64  `json:"new_stability"`
	NewDifficulty    float64  `json:"new_difficulty"`
	Retrievability   *float64 `json:"retrievability"`
	ModelKind        string   `json:"model_kind"`
	ParamsVersion    string   `json:"params_version"`
}

// Compute calls train-service /fsrs/compute. It returns (nil,false) only on success;
// every error or invalid payload is reported as degraded so the caller never computes FSRS locally.
func (c *Client) Compute(ctx context.Context, req ComputeRequest) (*ComputeResult, bool) {
	body, _ := json.Marshal(req)
	attempts := 1 + c.TrainRetries
	if attempts < 1 {
		attempts = 1
	}
	tok, tokErr := c.Tokens.Token(ctx)
	if tokErr != nil {
		return nil, true
	}
	for i := 0; i < attempts; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return nil, true
			case <-time.After(30 * time.Millisecond):
			}
		}
		tctx, cancel := context.WithTimeout(ctx, c.TrainTimeout)
		request, _ := http.NewRequestWithContext(tctx, http.MethodPost, c.TrainBase+"/train/fsrs/compute", bytes.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", "Bearer "+tok)
		resp, err := c.HTTP.Do(request)
		if err != nil {
			cancel()
			continue
		}
		pay, rerr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		cancel()
		if resp.StatusCode == 401 && i+1 < attempts {
			c.Tokens.Invalidate(tok)
			tok, tokErr = c.Tokens.Token(ctx)
			if tokErr != nil {
				return nil, true
			}
			continue
		}
		if rerr != nil || resp.StatusCode != 200 {
			continue
		}
		var env envelope
		if json.Unmarshal(pay, &env) != nil || env.Code != 0 {
			continue
		}
		var data ComputeResult
		if json.Unmarshal(env.Data, &data) != nil {
			continue
		}
		if data.ModelKind != "universal" && data.ModelKind != "personalized" {
			continue
		}
		return &data, false
	}
	return nil, true
}

type ComputeBatchItem struct {
	ItemID      string   `json:"item_id"`
	WordID      string   `json:"word_id"`
	Rating      string   `json:"rating"`
	HintLevel   string   `json:"hint_level"`
	ElapsedDays *int     `json:"elapsed_days"`
	Stability   *float64 `json:"stability"`
	Difficulty  *float64 `json:"difficulty"`
	ReviewedAt  string   `json:"reviewed_at,omitempty"`
}

type ComputeBatchRequest struct {
	UserID int64              `json:"user_id"`
	Items  []ComputeBatchItem `json:"items"`
}

type ComputeBatchResult struct {
	ItemID           string
	NextIntervalDays int
	NewStability     float64
	NewDifficulty    float64
	Retrievability   *float64
}

type ComputeBatchResponse struct {
	ModelKind     string
	ParamsVersion string
	Results       []ComputeBatchResult
}

type rawComputeBatchResult struct {
	ItemID           string   `json:"item_id"`
	NextIntervalDays *int     `json:"next_interval_days"`
	NewStability     *float64 `json:"new_stability"`
	NewDifficulty    *float64 `json:"new_difficulty"`
	Retrievability   *float64 `json:"retrievability"`
}

type rawComputeBatchData struct {
	ModelKind     string                  `json:"model_kind"`
	ParamsVersion string                  `json:"params_version"`
	Results       []rawComputeBatchResult `json:"results"`
}

// ComputeBatch calls train-service /train/fsrs/compute-batch once for one
// plan's pending answers. (nil, true) means degraded; the caller must then
// roll back its transaction and never compute FSRS locally. Missing fields,
// a shortened/reordered result list, or non-finite numbers are all treated as
// transport/protocol failure so the whole batch stays all-or-nothing.
func (c *Client) ComputeBatch(ctx context.Context, userID int64, items []ComputeBatchItem) (*ComputeBatchResponse, bool) {
	if len(items) == 0 || len(items) > 50 {
		return nil, true
	}
	req := ComputeBatchRequest{UserID: userID, Items: items}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, true
	}
	attempts := 1 + c.TrainRetries
	if attempts < 1 {
		attempts = 1
	}
	tok, tokErr := c.Tokens.Token(ctx)
	if tokErr != nil {
		return nil, true
	}
	for i := 0; i < attempts; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return nil, true
			case <-time.After(30 * time.Millisecond):
			}
		}
		tctx, cancel := context.WithTimeout(ctx, c.TrainTimeout)
		request, _ := http.NewRequestWithContext(tctx, http.MethodPost, c.TrainBase+"/train/fsrs/compute-batch", bytes.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", "Bearer "+tok)
		resp, err := c.HTTP.Do(request)
		if err != nil {
			cancel()
			continue
		}
		pay, rerr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		cancel()
		if resp.StatusCode == 401 && i+1 < attempts {
			c.Tokens.Invalidate(tok)
			tok, tokErr = c.Tokens.Token(ctx)
			if tokErr != nil {
				return nil, true
			}
			continue
		}
		if rerr != nil || resp.StatusCode != 200 {
			continue
		}
		var env envelope
		if json.Unmarshal(pay, &env) != nil || env.Code != 0 {
			continue
		}
		var data rawComputeBatchData
		if json.Unmarshal(env.Data, &data) != nil {
			continue
		}
		if data.ModelKind != "universal" && data.ModelKind != "personalized" {
			continue
		}
		if strings.TrimSpace(data.ParamsVersion) == "" || len(data.Results) != len(items) {
			continue
		}
		out := ComputeBatchResponse{ModelKind: data.ModelKind, ParamsVersion: data.ParamsVersion, Results: make([]ComputeBatchResult, 0, len(items))}
		valid := true
		for j, rr := range data.Results {
			if rr.ItemID != items[j].ItemID || rr.NextIntervalDays == nil || rr.NewStability == nil || rr.NewDifficulty == nil || *rr.NextIntervalDays <= 0 || math.IsNaN(*rr.NewStability) || math.IsInf(*rr.NewStability, 0) || math.IsNaN(*rr.NewDifficulty) || math.IsInf(*rr.NewDifficulty, 0) || *rr.NewStability <= 0 || *rr.NewDifficulty <= 0 {
				valid = false
				break
			}
			if rr.Retrievability != nil && (math.IsNaN(*rr.Retrievability) || math.IsInf(*rr.Retrievability, 0)) {
				valid = false
				break
			}
			out.Results = append(out.Results, ComputeBatchResult{ItemID: rr.ItemID, NextIntervalDays: *rr.NextIntervalDays, NewStability: *rr.NewStability, NewDifficulty: *rr.NewDifficulty, Retrievability: rr.Retrievability})
		}
		if !valid {
			continue
		}
		return &out, false
	}
	return nil, true
}

func IsDependency(err error) bool             { var e *DependencyError; return errors.As(err, &e) }
func PathEscape(s string) string              { return url.PathEscape(s) }
func JoinURL(base, path string) string        { return strings.TrimRight(base, "/") + path }
func fmtErr(format string, args ...any) error { return fmt.Errorf(format, args...) }

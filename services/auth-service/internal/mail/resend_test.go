package mail

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newTestResendClient(server *httptest.Server) *Client {
	return &Client{
		apiKey:     "re_test_key_sentinel",
		from:       "Retain the Word <no-reply@lword.online>",
		endpoint:   server.URL + "/emails",
		httpClient: &http.Client{Timeout: time.Second},
	}
}

func TestSendVerificationCodeSuccessRequest(t *testing.T) {
	var calls atomic.Int32
	var gotMethod, gotPath, gotAuth, gotContentType string
	var gotReq sendRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		gotMethod, gotPath = r.Method, r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotContentType = r.Header.Get("Content-Type")
		if err := json.NewDecoder(r.Body).Decode(&gotReq); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "{\"id\":\"email-123\"}")
	}))
	defer server.Close()

	c := newTestResendClient(server)
	if err := c.SendVerificationCode(context.Background(), "a@example.com", "000123", 10*time.Minute); err != nil {
		t.Fatalf("SendVerificationCode: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("requests = %d, want 1", calls.Load())
	}
	if gotMethod != http.MethodPost || gotPath != "/emails" {
		t.Fatalf("request = %s %s", gotMethod, gotPath)
	}
	if gotAuth != "Bearer re_test_key_sentinel" || gotContentType != "application/json" {
		t.Fatalf("headers auth=%q content-type=%q", gotAuth, gotContentType)
	}
	if gotReq.From != c.from || len(gotReq.To) != 1 || gotReq.To[0] != "a@example.com" {
		t.Fatalf("from/to = %q / %v", gotReq.From, gotReq.To)
	}
	if gotReq.Subject != "你的 Retain the Word 注册验证码" {
		t.Fatalf("subject = %q", gotReq.Subject)
	}
	if gotReq.Text != verificationText("000123", 10*time.Minute) {
		t.Fatalf("text = %q", gotReq.Text)
	}
	if !strings.Contains(gotReq.Text, "000123") || !strings.Contains(gotReq.Text, "10 分钟内有效") || strings.Contains(gotReq.Text, "http") {
		t.Fatalf("unexpected text: %q", gotReq.Text)
	}
}

func TestVerificationTextUsesConfiguredTTL(t *testing.T) {
	if got := verificationText("123456", 10*time.Minute); got != "你的 Retain the Word 注册验证码：123456。10 分钟内有效。验证码只能使用一次，请不要转发给他人。如果这不是你本人操作，请忽略这封邮件；如果你已有账号，请直接登录。" {
		t.Fatalf("10m text = %q", got)
	}
	cases := []struct {
		ttl  time.Duration
		want string
	}{
		{time.Minute, "1 分钟"},
		{90 * time.Second, "90 秒"},
		{500 * time.Millisecond, "1 秒"},
		{0, "1 秒"},
	}
	for _, tc := range cases {
		if got := ttlLabel(tc.ttl); got != tc.want {
			t.Errorf("ttlLabel(%s) = %q, want %q", tc.ttl, got, tc.want)
		}
	}
}

func TestSendVerificationCodeFailuresDoNotLeakOrRetry(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
	}{
		{"http400", http.StatusBadRequest, "{\"message\":\"PROVIDER_SECRET_BODY\"}"},
		{"http429", http.StatusTooManyRequests, "{\"message\":\"PROVIDER_SECRET_BODY\"}"},
		{"http500", http.StatusInternalServerError, "PROVIDER_SECRET_BODY"},
		{"missing_id", http.StatusOK, "{}"},
		{"blank_id", http.StatusOK, "{\"id\":\"   \"}"},
		{"invalid_json", http.StatusOK, "PROVIDER_SECRET_BODY"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			err := newTestResendClient(server).SendVerificationCode(context.Background(), "a@example.com", "code987654", 10*time.Minute)
			if err == nil {
				t.Fatal("expected error")
			}
			if calls.Load() != 1 {
				t.Fatalf("requests = %d, want 1", calls.Load())
			}
			for _, leaked := range []string{"PROVIDER_SECRET_BODY", "code987654", "re_test_key_sentinel"} {
				if strings.Contains(err.Error(), leaked) {
					t.Fatalf("error leaked %q: %v", leaked, err)
				}
			}
		})
	}
}

func TestSendVerificationCodeTimesOutOnce(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		select {
		case <-release:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusGatewayTimeout)
		_, _ = io.WriteString(w, fmt.Sprintf("PROVIDER_SECRET_BODY"))
	}))
	defer func() {
		close(release)
		server.Close()
	}()
	c := newTestResendClient(server)
	c.httpClient.Timeout = 30 * time.Millisecond
	start := time.Now()
	err := c.SendVerificationCode(context.Background(), "a@example.com", "123456", 10*time.Minute)
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("timeout took too long: %s", time.Since(start))
	}
	if calls.Load() != 1 {
		t.Fatalf("requests = %d, want 1", calls.Load())
	}
	if strings.Contains(err.Error(), "PROVIDER_SECRET_BODY") {
		t.Fatalf("error leaked provider body: %v", err)
	}
}

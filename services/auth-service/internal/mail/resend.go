// Package mail 通过 Resend 发送事务邮件。
package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const resendEndpoint = "https://api.resend.com/emails"

// Client 是 Resend 的最小 HTTP 客户端，不引入 SDK。
type Client struct {
	apiKey     string
	from       string
	endpoint   string
	httpClient *http.Client
}

// NewResend 返回使用 5 秒超时的 Resend 客户端。
func NewResend(apiKey, from string) *Client {
	return &Client{
		apiKey:     apiKey,
		from:       from,
		endpoint:   resendEndpoint,
		httpClient: &http.Client{Timeout: 5 * time.Second},
	}
}

type sendRequest struct {
	From    string   `json:"from"`
	To      []string `json:"to"`
	Subject string   `json:"subject"`
	Text    string   `json:"text"`
}

// SendVerificationCode 发送 6 位邮箱验证码。只有 2xx 且响应含 id 才算成功；
// 调用方只发起一次请求，不在这里自动重试。
func (c *Client) SendVerificationCode(ctx context.Context, to, code string, ttl time.Duration) error {
	payload, err := json.Marshal(sendRequest{
		From:    c.from,
		To:      []string{to},
		Subject: "你的 Retain the Word 注册验证码",
		Text:    verificationText(code, ttl),
	})
	if err != nil {
		return fmt.Errorf("resend: marshal request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("resend: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		// 不回传请求头、正文或 provider 原始响应。
		return fmt.Errorf("resend: request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return fmt.Errorf("resend: read response: %w", err)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("resend: status %d", resp.StatusCode)
	}
	var result struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return fmt.Errorf("resend: invalid response JSON")
	}
	if strings.TrimSpace(result.ID) == "" {
		return fmt.Errorf("resend: response missing id")
	}
	return nil
}

func verificationText(code string, ttl time.Duration) string {
	return fmt.Sprintf("你的 Retain the Word 注册验证码：%s。%s内有效。验证码只能使用一次，请不要转发给他人。如果这不是你本人操作，请忽略这封邮件；如果你已有账号，请直接登录。", code, ttlLabel(ttl))
}

func ttlLabel(ttl time.Duration) string {
	if ttl > 0 && ttl%time.Minute == 0 {
		return fmt.Sprintf("%d 分钟", int(ttl/time.Minute))
	}
	seconds := int(ttl / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	return fmt.Sprintf("%d 秒", seconds)
}

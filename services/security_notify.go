package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"go.laravel.com/mail"
)

func (c SecurityConfig) send(ctx context.Context, title, body string) {
	if c.Email != "" {
		driver, mailer, err := MailSettings(ctx)
		if err != nil || driver == "log" || mailer.Send(ctx, mail.Message{To: []mail.Address{{Email: c.Email}}, Subject: title, Text: body}) != nil {
			slog.WarnContext(ctx, "安全告警邮件未送达")
		}
	}
	text := title + " · " + body
	if c.WeCom != "" && !postAlert(ctx, c.WeCom, map[string]any{"msgtype": "text", "text": map[string]string{"content": text}}) {
		slog.WarnContext(ctx, "企业微信告警未送达")
	}
	if c.Feishu != "" && !postAlert(ctx, c.Feishu, map[string]any{"msg_type": "text", "content": map[string]string{"text": text}}) {
		slog.WarnContext(ctx, "飞书告警未送达")
	}
}

func postAlert(ctx context.Context, endpoint string, body any) bool {
	data, err := json.Marshal(body)
	if err != nil {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("禁止重定向") }}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var result struct {
		Code       *int `json:"code"`
		ErrCode    *int `json:"errcode"`
		StatusCode *int `json:"StatusCode"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&result) != nil {
		return false
	}
	if weComHook.MatchString(endpoint) {
		return result.ErrCode != nil && *result.ErrCode == 0
	}
	if result.Code != nil {
		return *result.Code == 0
	}
	return result.StatusCode != nil && *result.StatusCode == 0
}

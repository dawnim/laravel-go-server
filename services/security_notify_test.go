package services

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type alertTransport struct{ requests map[string]string }

func (s alertTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	s.requests[r.URL.Host] = string(raw)
	reply := `{"code":0}`
	if r.URL.Host == "qyapi.weixin.qq.com" {
		reply = `{"errcode":0}`
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
}

func TestSecurityBotNotifications(t *testing.T) {
	cfg := SecurityConfig{WeCom: "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=test_token", Feishu: "https://open.feishu.cn/open-apis/bot/v2/hook/test_token"}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	requests := map[string]string{}
	old := http.DefaultTransport
	http.DefaultTransport = alertTransport{requests}
	defer func() { http.DefaultTransport = old }()
	cfg.send(t.Context(), "安全审计", "1 条告警")
	for host, want := range map[string]string{
		"qyapi.weixin.qq.com": `"text":{"content":"安全审计 · 1 条告警"}`,
		"open.feishu.cn":      `"content":{"text":"安全审计 · 1 条告警"}`,
	} {
		if !strings.Contains(requests[host], want) || strings.Contains(requests[host], "test_token") {
			t.Fatalf("invalid payload for %s", host)
		}
	}
	cfg.Feishu = "https://open.feishu.cn.invalid/open-apis/bot/v2/hook/test_token"
	if cfg.Validate() == nil {
		t.Fatal("unrecognized host accepted")
	}
}

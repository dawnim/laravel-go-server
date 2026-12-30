package telegram

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestDiscoverChats(t *testing.T) {
	const updates = `{"ok":true,"result":[
		{"message":{"chat":{"type":"group","id":-1,"title":"old"},"text":"private"}},
		{"message":{"chat":{"type":"group","id":-1,"title":"old"},"migrate_to_chat_id":-10001}},
		{"edited_message":{"chat":{"type":"supergroup","id":-10001,"title":"New"}}},
		{"message":{"chat":{"type":"private","id":12,"title":"Private"}}},
		{"message":{"chat":{"type":"channel","id":-9,"title":"Channel"}}},
		{"my_chat_member":{"chat":{"type":"group","id":-2,"title":"Other"},"new_chat_member":{"status":"member"}}},
		{"message":{"chat":{"type":"group","id":-4,"title":"Gone"}}},
		{"my_chat_member":{"chat":{"type":"group","id":-4,"title":"Gone"},"new_chat_member":{"status":"left"}}},
		{"message":{"chat":{"type":"group","id":-5,"title":"Exit"},"left_chat_member":{"id":123}}}
	]}`
	var methods []string
	c := botApp(t, func(r *http.Request) (*http.Response, error) {
		method := strings.TrimPrefix(r.URL.Path, "/bot123:test/")
		methods = append(methods, method)
		var raw string
		switch method {
		case "getWebhookInfo":
			raw = `{"ok":true,"result":{"url":"","pending_update_count":111}}`
		case "getMe":
			raw = `{"ok":true,"result":{"id":123,"username":"ExampleBot"}}`
		case "getUpdates":
			var params map[string]int
			if json.NewDecoder(r.Body).Decode(&params) != nil || len(params) != 1 || params["limit"] != 100 || r.URL.RawQuery != "" {
				t.Fatalf("unexpected getUpdates parameters: %v", params)
			}
			raw = updates
		default:
			t.Fatalf("unexpected method %s", method)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(raw))}, nil
	})
	got, err := DiscoverChats(c.Context(), "123:test")
	if err != nil || got.Username != "ExampleBot" || !got.Limited || got.Webhook ||
		!slices.Equal(got.Chats, []Chat{{ID: "-10001", Title: "New"}, {ID: "-2", Title: "Other"}}) ||
		!slices.Equal(methods, []string{"getWebhookInfo", "getMe", "getUpdates"}) {
		t.Fatalf("list %+v, calls %v, error %v", got, methods, err)
	}
}

func TestDiscoveryDoesNotDisturbWebhook(t *testing.T) {
	calls := 0
	c := botApp(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if !strings.HasSuffix(r.URL.Path, "/getWebhookInfo") {
			t.Fatal("unexpected Telegram operation")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":{"url":"https://example.test/secret","pending_update_count":44}}`))}, nil
	})
	if _, err := DiscoverChats(c.Context(), "123:wrong/path"); err == nil {
		t.Fatal("accepted invalid token")
	}
	list, err := DiscoverChats(c.Context(), "123:test")
	raw, _ := json.Marshal(list)
	if err != nil || calls != 1 || !list.Webhook || strings.Contains(string(raw), "secret") {
		t.Fatal("webhook handling", err)
	}
}

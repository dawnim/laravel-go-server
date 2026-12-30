package telegram

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

type botTransport func(*http.Request) (*http.Response, error)

func (f botTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestBotRequests(t *testing.T) {
	for _, tt := range []struct {
		action, method string
		msg            Message
		want           string
	}{
		{"send", "sendMessage", Message{Text: "Hi", ParseMode: "HTML", ThreadID: 42, ReplyTo: 56,
			Keyboard: [][]Button{{{Text: "打开", URL: "https://example.org"}, {Text: "知道了", CallbackData: "ack"}}}},
			`{"chat_id":"-123","text":"Hi","parse_mode":"HTML","message_thread_id":42,"reply_parameters":{"message_id":56},"reply_markup":{"inline_keyboard":[[{"text":"打开","url":"https://example.org"},{"text":"知道了","callback_data":"ack"}]]}}`},
		{"send", "sendPhoto", Message{Photo: "photo-id", Text: "夏天"}, `{"chat_id":"-123","photo":"photo-id","caption":"夏天"}`},
		{"send", "sendVideo", Message{Video: "video-id"}, `{"chat_id":"-123","video":"video-id","caption":""}`},
		{"send", "sendDocument", Message{Document: "doc-id"}, `{"chat_id":"-123","document":"doc-id","caption":""}`},
		{"edit", "editMessageText", Message{Text: "OK"}, `{"chat_id":"-123","message_id":88,"text":"OK","reply_markup":{"inline_keyboard":[]}}`},
		{"edit", "editMessageCaption", Message{Photo: "photo-id", Text: "秋天"}, `{"chat_id":"-123","message_id":88,"caption":"秋天","reply_markup":{"inline_keyboard":[]}}`},
		{"delete", "deleteMessage", Message{Text: "ignored"}, `{"chat_id":"-123","message_id":88}`},
	} {
		t.Run(tt.method, func(t *testing.T) {
			if tt.action != "delete" {
				if err := validate(tt.msg); err != nil {
					t.Fatal(err)
				}
			}
			client := &http.Client{Transport: botTransport(func(r *http.Request) (*http.Response, error) {
				if r.Method != "POST" || r.URL.String() != "https://api.telegram.org/bottest/"+tt.method || r.Header.Get("Content-Type") != "application/json" {
					t.Fatal("wrong endpoint or headers")
				}
				var got, want map[string]any
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal([]byte(tt.want), &want); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("got %#v, want %#v", got, want)
				}
				response := `{"ok":true,"result":{"message_id":88}}`
				if tt.action == "delete" {
					response = `{"ok":true,"result":true}`
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response))}, nil
			})}
			var messageID int64
			if tt.action != "send" {
				messageID = 88
			}
			id, delay, err := call(t.Context(), client, "test", "-123", messageID, tt.action, tt.msg)
			if err != nil || delay != 0 || id != 88 {
				t.Fatalf("got %d %s %v", id, delay, err)
			}
		})
	}
}

func TestBotErrors(t *testing.T) {
	for _, tt := range []struct {
		action string
		status int
		reply  string
		ok     bool
		delay  time.Duration
	}{
		{"send", 429, `{"ok":false,"parameters":{"retry_after":17}}`, false, 17 * time.Second},
		{"send", 429, `invalid`, false, time.Second},
		{"edit", 400, `{"ok":false,"error_code":400,"description":"Bad Request: message is not modified: same content"}`, true, 0},
		{"delete", 400, `{"ok":false,"error_code":400,"description":"Bad Request: message to delete not found"}`, true, 0},
		{"send", 403, `{"ok":false,"error_code":403,"description":"private data"}`, false, 0},
		{"send", 200, `{"ok":true,"result":{}}`, false, 0},
		{"send", 0, "", false, 0},
	} {
		client := &http.Client{Transport: botTransport(func(r *http.Request) (*http.Response, error) {
			if tt.status == 0 {
				return nil, errors.New("private data")
			}
			return &http.Response{StatusCode: tt.status, Body: io.NopCloser(strings.NewReader(tt.reply))}, nil
		})}
		id, delay, err := call(t.Context(), client, "secret-token", "-123", 88, tt.action, Message{Text: "private data"})
		if tt.ok != (err == nil) || delay != tt.delay || tt.ok && id != 88 {
			t.Errorf("%s %d: got %d %s %v", tt.action, tt.status, id, delay, err)
		}
		if err != nil && (strings.Contains(err.Error(), "secret-token") || strings.Contains(err.Error(), "private data")) {
			t.Error("sensitive data exposed")
		}
	}
}

func TestMessageValidation(t *testing.T) {
	for _, msg := range []Message{
		{}, {Text: "  "}, {Text: "msg", TTL: -1}, {Text: "msg", TTL: 172800}, {Photo: "photo", Video: "video"}, {Photo: "photo", Document: "doc"},
		{Text: "Hi", Keyboard: [][]Button{{{Text: "open", URL: "https://example.org", CallbackData: "ack"}}}},
		{Text: "Hi", Keyboard: [][]Button{{{Text: "open", CallbackData: strings.Repeat("a", 65)}}}},
		{Text: "Hi", Keyboard: [][]Button{{{Text: "ok", CallbackData: "ok"}}}, RemoveKeyboard: true},
		{Text: "Hi", ReplyKeyboard: [][]ReplyButton{{{Text: "ok"}}}, RemoveKeyboard: true},
		{Text: "Hi", ReplyKeyboard: [][]ReplyButton{{{Text: "ID", RequestChat: &RequestChat{}, RequestUsers: &RequestUsers{}}}}},
		{Text: "Hi", ReplyKeyboard: [][]ReplyButton{{{Text: "ID", RequestUsers: &RequestUsers{MaxQuantity: 11}}}}},
	} {
		if validate(msg) == nil {
			t.Errorf("invalid message accepted: %+v", msg)
		}
	}
}

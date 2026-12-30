package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"

	"github.com/dawnim/laravel-go-server/models"
)

func TestLookup(t *testing.T) {
	c := botApp(t, nil)
	ctx := c.Context()
	fake := queuetest.New(c)
	me := botUser{ID: 123, Username: "TealBot"}
	handle := func(input string) {
		t.Helper()
		var u update
		if err := json.Unmarshal([]byte(input), &u); err != nil {
			t.Fatal(err)
		}
		if err := (Handlers{}).handle(ctx, me, u); err != nil {
			t.Fatal(err)
		}
	}
	sent := func(index int) Message {
		t.Helper()
		job := fake.Pushed[delivery]()[index]
		row, err := model.Find[models.AdminTelegramMessage](ctx, job.Job.ID)
		if err != nil || job.Queue != Queue || job.Job.Remove {
			t.Fatal("expected a queued reply", err)
		}
		return row.Payload.V
	}
	const private = `{"message":{"chat":{"type":"private","id":42},"from":{"id":42,"first_name":"A&B"},`
	const group = `{"message":{"chat":{"type":"supergroup","id":-998},"message_thread_id":7,"from":{"id":42,"username":"user"},`
	handle(group + `"text":"/my@AnotherBot"}}`)
	handle(group + `"users_shared":{"request_id":1001,"users":[{"user_id":22}]}}}`)
	handle(private + `"chat_shared":{"request_id":3010,"chat_id":-998}}}`)
	handle(`{"edited_message":{"chat":{"type":"private","id":42},"from":{"id":42},"text":"/my"}}`)
	handle(private + `"text":"/id"}}`)
	handle(private + `"text":"查飞机号"}}`)
	handle(group + `"text":"/id@tealbot"}}`)
	fake.AssertNothingPushed()

	handle(group + `"text":"/my@tealbot"}}`)
	m := sent(0)
	if m.ThreadID != 7 || m.ParseMode != "HTML" || m.TTL != 120 {
		t.Fatal(m)
	}
	for _, s := range []string{"<code>42</code>", "@user", "群组编号: <code>-998</code>", "话题编号: <code>7</code>", "<tg-spoiler>123</tg-spoiler>"} {
		if !strings.Contains(m.Text, s) {
			t.Fatalf("missing %q in %s", s, m.Text)
		}
	}
	handle(`{"callback_query":{"data":"main:query_tg_id","from":{"id":94},"message":{"chat":{"type":"group","id":-998},"from":{"id":123,"is_bot":true}}}}`)
	m = sent(1)
	if m.HasReplyKeyboard() || len(m.Keyboard) != 0 || !strings.Contains(m.Text, "私聊") || !strings.Contains(m.Text, "<code>94</code>") || strings.Contains(m.Text, "话题编号") || m.TTL != 120 {
		t.Fatal(m)
	}
	handle(private + `"text":"/my"}}`)
	if m := sent(2); m.TTL != 120 || strings.Contains(m.Text, "群组编号") {
		t.Fatal(m)
	}
	for i, text := range []string{"/start", "/start id", "start"} {
		handle(private + `"text":"` + text + `"}}`)
		m := sent(3 + i)
		if !strings.Contains(m.Text, "A&amp;B") || len(m.Keyboard) != 1 || len(m.Keyboard[0]) != 1 || m.Keyboard[0][0].CallbackData != lookupButton {
			t.Fatal(m)
		}
	}
	const click = `{"callback_query":{"data":"main:query_tg_id","from":{"id":42},"message":{"chat":{"type":"private","id":42},"from":{"id":123,"is_bot":true}}}}`
	for i, tt := range []struct{ shared, want string }{
		{`"users_shared":{"request_id":1001,"users":[{"user_id":9876543210}]}`, "个人ID: 9876543210"},
		{`"chat_shared":{"request_id":2001,"chat_id":-1009876543210}`, "群组ID: -1009876543210"},
		{`"chat_shared":{"request_id":2002,"chat_id":-200}`, "频道ID: -200"},
	} {
		index := 6 + 3*i
		handle(click)
		row := sent(index).ReplyKeyboard[0]
		if row[0].RequestUsers.RequestID != pickUsers || row[0].RequestUsers.MaxQuantity != 0 || row[1].RequestChat.ChatIsChannel || !row[2].RequestChat.ChatIsChannel {
			t.Fatal("incorrect Telegram picker")
		}
		handle(private + tt.shared + "}}")
		if m := sent(index + 1); !m.RemoveKeyboard || m.Text != tt.want || m.TTL != 0 {
			t.Fatal(m)
		}
		jobs := fake.Pushed[delivery]()
		if !jobs[index+2].Job.Remove || jobs[index+2].Job.ID != jobs[index].Job.ID {
			t.Fatal("wrong prompt removed")
		}
	}
}

func TestReceiverAndCustomHandlers(t *testing.T) {
	var commands, clicks, polls, answers, writes int
	var cancel context.CancelFunc
	c := botApp(t, func(r *http.Request) (*http.Response, error) {
		var result string
		switch strings.TrimPrefix(r.URL.Path, "/bot123:test/") {
		case "getWebhookInfo":
			result = `{"pending_update_count":2}`
		case "getMe":
			result = `{"id":123,"username":"TealBot"}`
		case "getMyCommands":
			result = `[{"command":"start","description":"开始使用机器人"},{"command":"my","description":"获取我的信息"},{"command":"report","description":"日报"}]`
			if writes == 0 {
				result = `[{"command":"id","description":"查号"},{"command":"report","description":"日报"}]`
			}
		case "setMyCommands":
			writes++
			var body struct{ Commands []struct{ Command string } }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Commands) != 3 || body.Commands[0].Command != "start" || body.Commands[1].Command != "my" || body.Commands[2].Command != "report" {
				t.Fatal("wrong command menu", body, err)
			}
			result = "true"
		case "getUpdates":
			var params map[string]int
			if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
				t.Fatal(err)
			}
			polls++
			if params["timeout"] == 0 || params["offset"] != []int{0, 87, 88}[polls-1] {
				t.Fatal("unexpected concurrent request or cursor", params)
			}
			result = `[{"update_id":86,"message":{"chat":{"type":"group","id":-2,"title":"运维"},"from":{"id":31},"text":"/report@TealBot   last week "}},
				{"update_id":87,"callback_query":{"id":"click","data":"report:today","from":{"id":35},"message":{"from":{"id":123,"is_bot":true},"chat":{"type":"group","id":-2},"message_id":65}}}]`
			if polls == 3 {
				cancel()
			}
		case "answerCallbackQuery":
			answers++
			result = "true"
		default:
			t.Fatalf("unexpected direct delivery %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":` + result + "}"))}, nil
	})
	ctx, stop := context.WithTimeout(c.Context(), 5*time.Second)
	cancel = stop
	defer stop()
	fake := queuetest.New(c)
	retry := errors.New("private 123:test")
	h := Handlers{
		Commands: map[string]Handler{"report": func(ctx context.Context, e Event) error {
			commands++
			if e.Args != "last week" || e.UserID != 31 || e.ChatID != "-2" {
				t.Fatal(e)
			}
			list, err := DiscoverChats(ctx, "123:test")
			if err != nil || len(list.Chats) != 1 || list.Chats[0].Title != "运维" {
				t.Fatal("discovery while polling", list, err)
			}
			_, err = e.Reply(ctx, Message{Text: "report"})
			return err
		}},
		Callbacks: map[string]Handler{"report:today": func(ctx context.Context, e Event) error {
			clicks++
			if e.UserID != 35 || e.MessageID != 65 || e.UpdateID != 87 {
				t.Fatal(e)
			}
			if clicks == 1 {
				return retry
			}
			return nil
		}},
	}
	if err := h.Poll(ctx); !errors.Is(err, retry) || strings.Contains(err.Error(), "123:test") || !strings.Contains(err.Error(), "87") {
		t.Fatal("handler error must preserve its cause but show only the update ID")
	}
	if err := h.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	if writes != 1 || commands != 1 || clicks != 2 || answers != 2 || len(fake.Pushed[delivery]()) != 1 {
		t.Fatal(commands, clicks, answers)
	}
}

func TestReceiverSavesCompletedUpdateOnShutdown(t *testing.T) {
	c := botApp(t, func(r *http.Request) (*http.Response, error) {
		var result string
		switch strings.TrimPrefix(r.URL.Path, "/bot123:test/") {
		case "getWebhookInfo":
			result = "{}"
		case "getMe":
			result = `{"id":123}`
		case "getMyCommands":
			return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader(`{"ok":false,"description":"Bad Request: FROZEN_METHOD_INVALID"}`))}, nil
		case "getUpdates":
			result = `[{"update_id":1,"message":{"chat":{"type":"private","id":42},"from":{"id":42},"text":"/done"}},{"update_id":2}]`
		default:
			t.Fatal("unexpected delivery")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":` + result + "}"))}, nil
	})
	ctx, stop := context.WithCancel(c.Context())
	defer stop()
	h := Handlers{Commands: map[string]Handler{"done": func(context.Context, Event) error {
		stop()
		return nil
	}}}
	if err := h.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	if offset, _, err := cache.Get[int64](c.Context(), keyPrefix+"123:offset"); err != nil || offset != 2 {
		t.Fatalf("offset after shutdown = %d, %v", offset, err)
	}
}

func TestReceiverOwnership(t *testing.T) {
	c := botApp(t, func(r *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(r.URL.Path, "/getWebhookInfo") {
			t.Fatal("receiver interfered with webhook")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":{"url":"https://example.test/private"}}`))}, nil
	})
	ctx := c.Context()
	if err := (Handlers{}).Poll(ctx); err == nil || !strings.Contains(err.Error(), "Webhook") {
		t.Fatal(err)
	}
	lock := cache.Lock(PollLock, time.Minute)
	if ok, err := lock.Acquire(ctx); !ok || err != nil {
		t.Fatal(err)
	}
	defer lock.Release(ctx)
	if err := (Handlers{}).Poll(ctx); err == nil || !strings.Contains(err.Error(), "重复启动") {
		t.Fatal(err)
	}
}

func TestIdentityExpiresAfterDelivery(t *testing.T) {
	for _, test := range []struct{ name, input string }{
		{"private", `{"message":{"chat":{"type":"private","id":42},"from":{"id":42},"text":"/my"}}`},
		{"group", `{"message":{"chat":{"type":"group","id":-998},"from":{"id":42},"text":"/my"}}`},
		{"click", `{"callback_query":{"data":"main:query_tg_id","from":{"id":42},"message":{"chat":{"type":"group","id":-998},"from":{"id":123,"is_bot":true}}}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			var calls []string
			c := botApp(t, func(r *http.Request) (*http.Response, error) {
				body, _ := io.ReadAll(r.Body)
				calls = append(calls, r.URL.Path+string(body))
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":{"message_id":97}}`))}, nil
			})
			fake := queuetest.New(c)
			var u update
			if err := json.Unmarshal([]byte(test.input), &u); err != nil {
				t.Fatal(err)
			}
			if err := (Handlers{}).handle(c.Context(), botUser{ID: 123}, u); err != nil {
				t.Fatal(err)
			}
			fake.AssertPushedTimes[delivery](1)
			c.Travel(3 * time.Minute).Attempt(fake.Pushed[delivery]()[0].Job).AssertSucceeded()
			fake.AssertPushedTimes[delivery](2)
			remove := fake.Pushed[delivery]()[1]
			if !remove.Job.Remove || remove.Queue != Queue || remove.Delay != 2*time.Minute {
				t.Fatal("expected deletion after 120 seconds", remove)
			}
			c.Travel(remove.Delay).Attempt(remove.Job).AssertSucceeded()
			if len(calls) != 2 || !strings.Contains(calls[0], "/sendMessage") || strings.Contains(calls[0], "群组编号") != (test.name != "private") || !strings.Contains(calls[1], "/deleteMessage") || !strings.Contains(calls[1], `"message_id":97`) {
				t.Fatal(calls)
			}
		})
	}
}

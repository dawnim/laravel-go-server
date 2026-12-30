package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queuetest"

	"github.com/dawnim/laravel-go-server/database/migrations"
)

type testPackage struct{}

func (testPackage) Register(r *laravel.Registrar) error {
	r.Migrations(migrations.All...)
	_, err := Register(r)
	return err
}

func botApp(t *testing.T, respond botTransport) *laraveltest.Client {
	t.Helper()
	c := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{testPackage{}}, Drivers: []db.Driver{sqlite.Driver},
		Migrations: []db.Migration{{Name: "0001_01_01_000002_create_cache_table", Run: cache.CreateTables}},
	}, laraveltest.Env(map[string]string{
		"APP_ENV": "testing", "DATABASE_URL": "sqlite::memory:", "QUEUE_CONNECTION": "database", "CACHE_STORE": "database",
	}), laraveltest.RefreshDatabase)
	if err := db.Table("admin_settings").Insert(c.Context(), db.Values{"key": "telegram", "val": db.NewJSON(bot{Enabled: true, Token: "123:test"}), "created_at": 0, "updated_at": 0}); err != nil {
		t.Fatal(err)
	}
	laravel.ServicesOf[apiClient](c.Context()).Transport = respond
	return c.FreezeSecond()
}

func TestQueuedMessageLifecycle(t *testing.T) {
	var requests []string
	c := botApp(t, func(r *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(r.Body)
		requests = append(requests, r.URL.Path+string(body))
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":{"message_id":97}}`))}, nil
	})
	ctx := c.Context()
	fake := queuetest.New(c)
	rollback := errors.New("cancel")
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := Send(ctx, "-1", Message{Text: "cancelled"}); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	fake.AssertNothingPushed()
	c.AssertDatabaseCount("admin_telegram_messages", 0)
	id, err := Send(ctx, "-1", Message{Photo: "picture", Text: "draft"})
	if err != nil {
		t.Fatal(err)
	}
	if err = Edit(ctx, id, Message{Text: "final"}); err != nil {
		t.Fatal(err)
	}
	if len(requests) != 0 {
		t.Fatal("producer contacted the Bot API")
	}
	jobs := fake.Pushed[delivery]()
	c.Attempt(jobs[0].Job).AssertDeleted()
	c.Attempt(jobs[1].Job).AssertSucceeded()
	c.Attempt(jobs[1].Job).AssertDeleted()
	c.AssertDatabaseHas("admin_telegram_messages", db.Values{"id": id, "message_id": 97, "status": "sent"})
	if err = Edit(ctx, id, Message{Text: "updated", RemoveKeyboard: true}); err == nil {
		t.Fatal("edited reply markup with a keyboard removal")
	}
	if err = Edit(ctx, id, Message{Text: "updated"}); err != nil {
		t.Fatal(err)
	}
	edit := fake.Pushed[delivery]()[2]
	c.Attempt(edit.Job).AssertReleasedAfter(3 * time.Second)
	c.Travel(3 * time.Second).Attempt(edit.Job).AssertSucceeded()
	if err = DeleteAfter(ctx, id, time.Minute); err != nil {
		t.Fatal(err)
	}
	remove := fake.Pushed[delivery]()[3]
	if remove.Delay != time.Minute {
		t.Fatal("lost delete delay")
	}
	c.Travel(time.Minute).Attempt(remove.Job).AssertSucceeded()
	c.Attempt(remove.Job).AssertDeleted()
	c.AssertDatabaseHas("admin_telegram_messages", db.Values{"id": id, "status": "deleted"})
	if err := Edit(ctx, id, Message{Text: "late"}); err == nil {
		t.Fatal("edited a deleted message")
	}
	for _, j := range fake.Pushed[delivery]() {
		if j.Queue != "telegram" || j.Job.ID != id {
			t.Fatal("wrong queue or message")
		}
	}
	if len(requests) != 3 || !strings.Contains(requests[0], "/sendPhoto") || !strings.Contains(requests[0], "final") ||
		!strings.Contains(requests[1], "/editMessageCaption") || !strings.Contains(requests[1], `"message_id":97`) ||
		!strings.Contains(requests[2], "/deleteMessage") || !strings.Contains(requests[2], `"message_id":97`) {
		t.Fatal(requests)
	}
}

func TestStaleJobCannotResendFailedRevision(t *testing.T) {
	calls := 0
	c := botApp(t, func(r *http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("timeout")
	})
	ctx := c.Context()
	fake := queuetest.New(c)
	id, err := Send(ctx, "1", Message{Text: "draft"})
	if err != nil {
		t.Fatal(err)
	}
	if err := Edit(ctx, id, Message{Text: "final"}); err != nil {
		t.Fatal(err)
	}
	jobs := fake.Pushed[delivery]()
	c.Attempt(jobs[1].Job).AssertFailed()
	c.Travel(time.Minute).Attempt(jobs[0].Job).AssertDeleted()
	if calls != 1 {
		t.Fatal("superseded job sent the message again")
	}
}

func TestEditDuringSendKeepsRemoteID(t *testing.T) {
	var id int64
	c := botApp(t, func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			if err := Edit(r.Context(), id, Message{Text: "updated"}); err != nil {
				t.Fatal(err)
			}
		} else if !strings.HasSuffix(r.URL.Path, "/editMessageText") {
			t.Fatal("unexpected delivery")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":{"message_id":17}}`))}, nil
	})
	fake := queuetest.New(c)
	id, err := Send(c.Context(), "1", Message{Text: "initial"})
	if err != nil {
		t.Fatal(err)
	}
	c.Attempt(fake.Pushed[delivery]()[0].Job).AssertSucceeded()
	c.AssertDatabaseHas("admin_telegram_messages", db.Values{"id": id, "status": "pending", "message_id": 17, "version": 2})
	c.Travel(time.Second).Attempt(fake.Pushed[delivery]()[1].Job).AssertSucceeded()
	c.AssertDatabaseHas("admin_telegram_messages", db.Values{"id": id, "status": "sent", "message_id": 17, "version": 2})
}

func TestQueuedReplyKeyboards(t *testing.T) {
	var markup map[string]any
	c := botApp(t, func(r *http.Request) (*http.Response, error) {
		var body struct {
			Markup map[string]any `json:"reply_markup"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		markup = body.Markup
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":{"message_id":12}}`))}, nil
	})
	fake := queuetest.New(c)
	for i, tc := range []struct {
		msg  Message
		want string
	}{
		{Message{Text: "请选择", ReplyKeyboard: [][]ReplyButton{{
			{Text: "个人", RequestUsers: &RequestUsers{RequestID: 1001, MaxQuantity: 10}},
			{Text: "群组", RequestChat: &RequestChat{RequestID: 2001}},
			{Text: "频道", RequestChat: &RequestChat{RequestID: 2002, ChatIsChannel: true}},
		}}}, `{"resize_keyboard":true,"one_time_keyboard":true,"keyboard":[[
			{"text":"个人","request_users":{"request_id":1001,"max_quantity":10}},
			{"text":"群组","request_chat":{"request_id":2001,"chat_is_channel":false}},
			{"text":"频道","request_chat":{"request_id":2002,"chat_is_channel":true}}
		]]}`},
		{Message{Text: "完成", RemoveKeyboard: true}, `{"remove_keyboard":true}`},
	} {
		id, err := Send(c.Context(), "1", tc.msg)
		if err != nil {
			t.Fatal(err)
		}
		c.Travel(time.Second).Attempt(fake.Pushed[delivery]()[i].Job).AssertSucceeded()
		var want map[string]any
		if err := json.Unmarshal([]byte(tc.want), &want); err != nil || !reflect.DeepEqual(markup, want) {
			t.Fatalf("reply markup: %v, want %s", markup, tc.want)
		}
		if err := Edit(c.Context(), id, Message{Text: "修改"}); err == nil {
			t.Fatal("edited a message sent with a reply keyboard")
		}
	}
}

func TestThrottleAndCancelPendingMessage(t *testing.T) {
	calls := 0
	c := botApp(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return &http.Response{StatusCode: 429, Body: io.NopCloser(strings.NewReader(`{"ok":false,"parameters":{"retry_after":9}}`))}, nil
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":{"message_id":7}}`))}, nil
	})
	ctx := c.Context()
	fake := queuetest.New(c)
	for _, chat := range []string{"1", "1", "2"} {
		if _, err := Send(ctx, chat, Message{Text: "hello"}); err != nil {
			t.Fatal(err)
		}
	}
	runs := fake.Pushed[delivery]()
	c.Attempt(runs[0].Job).AssertReleasedAfter(9 * time.Second)
	c.Travel(2 * time.Second)
	c.Attempt(runs[1].Job).AssertReleasedAfter(7 * time.Second)
	c.Attempt(runs[2].Job).AssertSucceeded()
	if err := Delete(ctx, runs[1].Job.ID); err != nil {
		t.Fatal(err)
	}
	c.Attempt(fake.Pushed[delivery]()[3].Job).AssertSucceeded()
	c.Travel(7 * time.Second)
	c.Attempt(runs[0].Job).AssertSucceeded()
	c.Attempt(runs[1].Job).AssertDeleted()
	if calls != 3 {
		t.Fatalf("got %d API requests", calls)
	}
}

func TestWorkerReloadsBotSettings(t *testing.T) {
	var paths []string
	c := botApp(t, func(r *http.Request) (*http.Response, error) {
		paths = append(paths, r.URL.Path)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":{"message_id":1}}`))}, nil
	})
	ctx := c.Context()
	fake := queuetest.New(c)
	for _, chat := range []string{"1", "2", "3"} {
		if _, err := Send(ctx, chat, Message{Text: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	jobs := fake.Pushed[delivery]()
	for i, value := range []bot{{Enabled: true, Token: "123:rotated"}, {Enabled: true, Token: "456:other"}, {Enabled: false, Token: "123:rotated"}} {
		if _, err := db.Table("admin_settings").WhereEq("key", "telegram").Update(ctx, db.Values{"val": db.NewJSON(value)}); err != nil {
			t.Fatal(err)
		}
		run := c.Attempt(jobs[i].Job)
		if i == 0 {
			run.AssertSucceeded()
		} else {
			run.AssertFailed()
			c.AssertDatabaseHas("admin_telegram_messages", db.Values{"id": jobs[i].Job.ID, "status": "failed"})
		}
	}
	if len(paths) != 1 || paths[0] != "/bot123:rotated/sendMessage" {
		t.Fatalf("unexpected calls: %v", paths)
	}
	if _, err := Send(ctx, "1", Message{Text: "disabled"}); err == nil {
		t.Fatal("queued message with bot disabled")
	}
}

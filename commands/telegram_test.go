package commands

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"

	"github.com/dawnim/laravel-go-server/services"
	"github.com/dawnim/laravel-go-server/support/telegram"
)

func TestTelegramSupervision(t *testing.T) {
	c := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{operationsPackage{}}, Drivers: []db.Driver{sqlite.Driver},
		Migrations: []db.Migration{{Name: "0001_01_01_000002_create_cache_table", Run: cache.CreateTables}},
	}, laraveltest.Env(map[string]string{
		"APP_ENV": "testing", "DATABASE_URL": "sqlite::memory:", "QUEUE_CONNECTION": "database", "CACHE_STORE": "database",
	}), laraveltest.RefreshDatabase)
	ctx := c.Context()
	cfg := config.From(ctx)
	pool := &services.WorkerPool{Node: "main", MaxProcesses: 4, Queues: Queues{Serial: []string{telegram.Queue}}.workers(cfg, 2)}
	plan := func(only string) *manager {
		t.Helper()
		m, err := (&Start{pool: pool, only: only}).plan(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	if plan("").telegram == nil || plan("http,parallel,schedule,ws").telegram != nil {
		t.Fatal("wrong Telegram role")
	}
	main, standby := plan("serial"), plan("telegram")
	now := time.Now()
	if main.syncTelegram(ctx, now) || len(main.children) != 1 || main.children[0].Queue == "" {
		t.Fatal("unconfigured bot should keep only its delivery worker")
	}
	worker := main.children[0]
	settings := db.Table("admin_settings")
	if err := settings.Insert(ctx, db.Values{"key": "telegram", "val": "{}", "created_at": 0, "updated_at": 0}); err != nil {
		t.Fatal(err)
	}
	set := func(enabled bool, token, chats string) {
		t.Helper()
		_, err := settings.WhereEq("key", "telegram").Update(ctx, db.Values{"val": db.NewJSON(map[string]any{"enabled": enabled, "token": token, "chats": chats})})
		if err != nil {
			t.Fatal(err)
		}
	}
	set(true, "123:first", "-1")
	if !main.syncTelegram(ctx, now) || standby.syncTelegram(ctx, now) || len(main.children) != 2 {
		t.Fatal("expected one active poller")
	}
	first := main.telegram.child
	set(true, "123:first", "-2")
	if main.syncTelegram(ctx, now) || main.telegram.child != first {
		t.Fatal("changing alert recipients restarted the poller")
	}
	set(true, "123:second", "-2")
	if !main.syncTelegram(ctx, now) || main.telegram.child == first || main.children[0] != worker {
		t.Fatal("same bot token rotation did not replace just the poller")
	}
	set(true, "987:other", "-3")
	if standby.syncTelegram(ctx, now) || !main.syncTelegram(ctx, now) {
		t.Fatal("swapping bot IDs must not overlap receivers")
	}
	status, err := json.Marshal(main.children)
	if err != nil || strings.Contains(string(status), "987:other") || strings.Contains(string(status), main.telegram.lock.Owner()) {
		t.Fatal("status exposed a secret", err)
	}
	set(false, "987:other", "-3")
	if !main.syncTelegram(ctx, now) || len(main.children) != 1 || main.children[0] != worker {
		t.Fatal("disabling the bot must only stop polling")
	}
	set(true, "987:other", "")
	if !standby.syncTelegram(ctx, now) || main.syncTelegram(ctx, now) {
		t.Fatal("standby failed to take over")
	}
	standby.shutdown(ctx)
	if !main.syncTelegram(ctx, now) {
		t.Fatal("shutdown did not release the lease")
	}
	main.shutdown(ctx)
}

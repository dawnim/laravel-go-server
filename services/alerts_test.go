package services

import (
	"context"
	"encoding/json/v2"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	laravel "go.laravel.com"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/redis"

	"github.com/dawnim/laravel-go-server/database/migrations"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/support/telegram"
)

type alertPackage struct{}

func (alertPackage) Register(r *laravel.Registrar) error {
	RegisterNotifications(r)
	if err := RegisterOptions(r, nil); err != nil {
		return err
	}
	r.Migrations(migrations.All...)
	r.Services(&WorkerPool{Queues: []WorkerQueue{{Name: "parallel", Connection: "redis", Group: "parallel", Concurrency: 2}}, Metrics: true})
	r.Jobs(alertJob{})
	_, err := telegram.Register(r)
	return err
}

type alertJob struct{}

func (alertJob) Handle(context.Context) error { return nil }

func TestOperationsAlertsArePrivateAndCoalesced(t *testing.T) {
	server := miniredis.RunT(t)
	app := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{alertPackage{}}, Drivers: []db.Driver{sqlite.Driver}}, laraveltest.Env(map[string]string{
		"APP_ENV": "testing", "DATABASE_URL": "sqlite::memory:", "BROADCAST_CONNECTION": "discard", "BROADCAST_QUEUE": "broadcast", "BROADCAST_QUEUE_CONNECTION": "redis", "CACHE_STORE": "redis", "QUEUE_CONNECTION": "redis", "REDIS_QUEUE": "parallel", "REDIS_URL": "redis://" + server.Addr(),
	}), laraveltest.RefreshDatabase)
	ctx := app.Context()
	for _, user := range []models.AdminUser{{Username: "enabled", SuperAdmin: true, Status: 1}, {Username: "inactive", SuperAdmin: true, Status: 2}, {Username: "viewer", Status: 1}} {
		user.RoleIDs, user.PositionIDs = db.NewJSON([]int64{}), db.NewJSON([]int64{})
		if err := model.Create(ctx, &user); err != nil {
			t.Fatal(err)
		}
	}
	const secret = "PRIVATE_INPUT"
	task := func(status string) {
		t.Helper()
		log := models.AdminTaskLog{TaskID: 42, Name: secret, Status: status, Error: secret}
		if err := model.Create(ctx, &log); err != nil {
			t.Fatal(err)
		}
		TaskAlert(ctx, log.TaskID, status == "failed")
	}
	task("failed")
	task("failed")
	if err := model.Create(ctx, &models.AdminTaskLog{TaskID: 42, Name: secret, Status: "skipped"}); err != nil {
		t.Fatal(err)
	}
	app.AssertDatabaseCount("admin_notifications", 0)
	task("failed")
	task("failed")
	app.AssertDatabaseCount("admin_notifications", 1)
	task("success")
	task("success")
	app.AssertDatabaseCount("admin_notifications", 2)

	if _, err := queue.Dispatch(ctx, alertJob{}); err != nil {
		t.Fatal(err)
	}
	check := func(want int) {
		t.Helper()
		if err := QueueAlerts(ctx); err != nil {
			t.Fatal(err)
		}
		app.AssertDatabaseCount("admin_notifications", want)
	}
	check(2)
	check(3)
	check(3)
	worker := Worker{Node: "test", PID: 123, Connection: "redis", Queues: []string{"parallel"}, UpdatedAt: date.Now(ctx).Unix(), Concurrency: 2}
	put := func(key string, data any) {
		t.Helper()
		raw, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		if err := redis.From(ctx).HSet(ctx, key, worker.ID(), raw).Err(); err != nil {
			t.Fatal(err)
		}
	}
	put(workerKey(ctx, "workers"), worker)
	check(4)
	minute := date.Now(ctx).Truncate(time.Minute).Unix()
	put(metricKey(ctx, minute), []QueueMetric{{MetricKey: MetricKey{Minute: minute, Connection: "redis", Queue: "parallel", Job: secret}, Failed: 2}})
	check(5)
	check(5)
	put(metricKey(ctx, minute), []QueueMetric{})
	check(6)
	serial := WorkerQueue{Name: "wallet", Group: "serial", Connection: "redis"}
	for _, n := range []int{2, 2, 1} {
		if err := serial.alert(ctx, 0, n, 0); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := model.Query[models.AdminNotification]().Get(ctx)
	if err != nil || len(rows) != 8 {
		t.Fatalf("expected eight transitions, got %d: %v", len(rows), err)
	}
	for _, row := range rows {
		if row.UserID != 1 || strings.Contains(row.Title+row.Body+row.Path, secret) {
			t.Fatal("private content or recipient leaked")
		}
	}
}

func TestTelegramAlertUpdates(t *testing.T) {
	server := miniredis.RunT(t)
	app := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{alertPackage{}}, Drivers: []db.Driver{sqlite.Driver}}, laraveltest.Env(map[string]string{
		"APP_ENV": "testing", "DATABASE_URL": "sqlite::memory:", "BROADCAST_CONNECTION": "discard",
		"CACHE_STORE": "redis", "QUEUE_CONNECTION": "redis", "REDIS_QUEUE": "parallel", "REDIS_URL": "redis://" + server.Addr(),
	}), laraveltest.RefreshDatabase)
	ctx := app.Context()
	if err := SaveGroup(ctx, "telegram", db.NewJSON(map[string]any{"enabled": true, "token": "123:test", "chats": "-10,20"})); err != nil {
		t.Fatal(err)
	}
	for _, problem := range []string{"积压 10 条", "积压 10 条", "积压 15 条", "积压 15 条", ""} {
		incident(ctx, "queues", "queue:redis:parallel", "队列", "/monitor/queues", problem)
	}
	incident(ctx, "queues", "failure:redis:telegram", "机器人队列", "/monitor/queues", "失败")
	app.AssertDatabaseCount("admin_telegram_messages", 2)
	rows, err := model.Query[models.AdminTelegramMessage]().Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Version != 3 || !strings.Contains(r.Payload.V.Text, "已恢复") {
			t.Fatalf("unexpected alert: %+v", r)
		}
	}
	item := models.AdminLoginLog{Username: "private", IP: "192.0.2.1", Status: 2, CreatedAt: date.Now(ctx).Unix()}
	if err := model.InsertMany(ctx, []models.AdminLoginLog{item, item, item, item, item}); err != nil {
		t.Fatal(err)
	}
	if err := ScanSecurity(ctx); err != nil {
		t.Fatal(err)
	}
	app.AssertDatabaseCount("admin_telegram_messages", 4)
	last, err := model.Find[models.AdminTelegramMessage](ctx, 4)
	if err != nil || last.Payload.V.Text != "系统通知\n🔴 同一 IP 登录失败 1 条\n🔴 同一账号登录失败 1 条" {
		t.Fatalf("unsafe audit alert: %v, %v", last, err)
	}
	op := models.AdminOperationLog{AdminOperationSummary: models.AdminOperationSummary{Username: "private", Resource: "settings", Action: "update_options", CreatedAt: date.Now(ctx).Unix()}}
	if err := model.Create(ctx, &op); err != nil {
		t.Fatal(err)
	}
	if err := ScanSecurity(ctx); err != nil {
		t.Fatal(err)
	}
	app.AssertDatabaseCount("admin_telegram_messages", 6)
	last, err = model.Find[models.AdminTelegramMessage](ctx, 6)
	if err != nil || last.Payload.V.Text != "系统通知\n系统配置变更 1 条" {
		t.Fatalf("unexpected settings notification: %v, %v", last, err)
	}

	if err := SaveGroup(ctx, "telegram", db.NewJSON(map[string]any{"enabled": true, "token": "123:test", "chats": "-10", "chats_events": "tasks"})); err != nil {
		t.Fatal(err)
	}
	incident(ctx, "queues", "queue:redis:parallel", "队列", "/monitor/queues", "积压")
	notifyTelegram(ctx, "security", "安全审计", nil)
	app.AssertDatabaseCount("admin_telegram_messages", 6)
	incident(ctx, "tasks", "task:1", "定时任务", "/tools/tasks", "失败")
	app.AssertDatabaseCount("admin_telegram_messages", 7)
}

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
)

type alertPackage struct{}

func (alertPackage) Register(r *laravel.Registrar) error {
	RegisterNotifications(r)
	r.Migrations(migrations.All...)
	r.Services(&WorkerPool{Queues: []WorkerQueue{{Name: "parallel", Connection: "redis", Group: "parallel", Concurrency: 2}}, Metrics: true})
	r.Jobs(alertJob{})
	return nil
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
	app.AssertDatabaseCount("admin_notifications", 0)
	task("failed")
	task("failed")
	app.AssertDatabaseCount("admin_notifications", 1)
	task("success")
	task("success")
	app.AssertDatabaseCount("admin_notifications", 2)

	backup := Manifest{Backup: Backup{PlanID: 7, Name: secret, Error: secret}}
	backup.alert(ctx, false, true)
	backup.alert(ctx, false, true)
	backup.alert(ctx, false, false)
	app.AssertDatabaseCount("admin_notifications", 4)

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
	check(4)
	check(5)
	check(5)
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
	check(6)
	minute := date.Now(ctx).Truncate(time.Minute).Unix()
	put(metricKey(ctx, minute), []QueueMetric{{MetricKey: MetricKey{Minute: minute, Connection: "redis", Queue: "parallel", Job: secret}, Failed: 2}})
	check(7)
	check(7)
	put(metricKey(ctx, minute), []QueueMetric{})
	check(8)
	serial := WorkerQueue{Name: "wallet", Group: "serial", Connection: "redis"}
	for _, n := range []int{2, 2, 1} {
		if err := serial.alert(ctx, 0, n, 0); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := model.Query[models.AdminNotification]().Get(ctx)
	if err != nil || len(rows) != 10 {
		t.Fatalf("expected ten transitions, got %d: %v", len(rows), err)
	}
	for _, row := range rows {
		if row.UserID != 1 || strings.Contains(row.Title+row.Body+row.Path, secret) {
			t.Fatal("private content or recipient leaked")
		}
	}
}

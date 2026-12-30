package commands

import (
	"context"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/queuetest"
	"go.laravel.com/schedule"
	"go.laravel.com/schema"

	"github.com/dawnim/laravel-go-server/database/migrations"
	"github.com/dawnim/laravel-go-server/jobs"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

type operationsPackage struct{}

func (operationsPackage) Register(r *laravel.Registrar) error {
	RegisterOperations(r)
	r.Migrations(migrations.All...)
	return nil
}

func operationsClient(t *testing.T, connection string) *laraveltest.Client {
	t.Helper()
	options := laravel.Options{
		Packages:   []laravel.Package{operationsPackage{}},
		Drivers:    []db.Driver{sqlite.Driver},
		Migrations: []db.Migration{{Name: "0001_01_01_000003_create_jobs_table", Run: queue.CreateTables}},
		Schedule: func(ctx context.Context, s *schedule.Schedule) {
			s.Call("business:weekly", func(context.Context) error { return nil }).Weekly()
		},
	}
	return laraveltest.New(t, options, laraveltest.Env(map[string]string{
		"APP_ENV": "testing", "CACHE_STORE": "memory", "DATABASE_URL": "sqlite::memory:",
	}), laraveltest.Queue(connection), laraveltest.RefreshDatabase)
}

func TestTaskScheduleAndPublicTargets(t *testing.T) {
	c := operationsClient(t, "database")
	ctx := c.Context()
	task := models.AdminTask{Name: "monitor", Method: "MONITOR", URL: "https://example.org", Timezone: "Asia/Shanghai", Cron: "0 2 * * *", Timeout: 5}
	if err := services.ValidateTask(ctx, &task); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"file:///etc/secret", "http://127.0.0.1", "http://[::ffff:127.0.0.1]", "https://10.0.0.1", "http://169.254.169.254", "http://user:secret@example.org"} {
		task.URL = target
		if err := services.ValidateTask(ctx, &task); err == nil {
			t.Fatalf("accepted %s", target)
		}
	}
	if _, err := services.NextRun(ctx, "invalid", task.Timezone, true); err == nil {
		t.Fatal("invalid cron")
	}
	next, err := services.NextRun(ctx, task.Cron, task.Timezone, true)
	if err != nil || time.Unix(next, 0).UTC().Hour() != 18 {
		t.Fatalf("time zone mismatch: %d, %v", next, err)
	}
	task.Enabled = true
	task.NextAt = 1
	if err := model.Create(ctx, &task); err != nil {
		t.Fatal(err)
	}
	items, err := services.Tasks(ctx)
	if err != nil || len(items) != 4 {
		t.Fatalf("task sources: %+v, %v", items, err)
	}
	// Two schedulers found the same due task. Only the first may enqueue it.
	for range 2 {
		if _, err := jobs.DispatchTask(ctx, task.ID, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := dispatchDue(ctx); err != nil {
		t.Fatal(err)
	}
	c.AssertDatabaseCount("admin_task_logs", 1).AssertDatabaseCount("jobs", 1)
}

func TestTaskDeliveryFailure(t *testing.T) {
	for _, driver := range []string{"database", "sync"} {
		t.Run(driver, func(t *testing.T) {
			c := operationsClient(t, driver).Freeze()
			ctx := c.Context()
			task := models.AdminTask{Name: "test", Method: "POST", URL: "http://localhost", Timeout: 1, Overlap: "skip",
				Cron: "* * * * *", Timezone: "UTC", Enabled: true, NextAt: 1}
			if err := model.Create(ctx, &task); err != nil {
				t.Fatal(err)
			}
			// No queue backend. Sync still executes immediately and fails validation.
			if err := schema.Drop(ctx, "jobs"); err != nil {
				t.Fatal(err)
			}
			if err := dispatchDue(ctx); err == nil {
				t.Fatal("missing dispatch error")
			}
			c.AssertDatabaseHas("admin_task_logs", db.Values{"status": "failed"})
			want := int64(1)
			if driver == "sync" {
				want = c.Now().Truncate(time.Minute).Add(time.Minute).Unix()
			}
			c.AssertDatabaseHas("admin_tasks", db.Values{"id": task.ID, "next_at": want})
		})
	}
}

func TestTaskOverlap(t *testing.T) {
	c := operationsClient(t, "database")
	ctx := c.Context()
	pushed := queuetest.New(c)
	for _, mode := range []string{"skip", "queue", "parallel"} {
		// A local URL fails validation as soon as the job is allowed to run.
		task := models.AdminTask{Name: mode, Method: "GET", URL: "http://localhost", Timeout: 1, Overlap: mode,
			Cron: "* * * * *", Timezone: "UTC", Enabled: true, NextAt: 1}
		if err := model.Create(ctx, &task); err != nil {
			t.Fatal(err)
		}
		if err := dispatchDue(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := jobs.DispatchTask(ctx, task.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	c.AssertDatabaseCount("admin_task_logs", 6).AssertDatabaseHas("admin_task_logs", db.Values{"task_id": 1, "status": "skipped"})
	pushed.AssertPushedTimes[jobs.RunTask](5)
	runs := pushed.Pushed[jobs.RunTask]()
	first, second, parallel := runs[1].Job, runs[2].Job, runs[4].Job
	c.Attempt(second).AssertReleasedAfter(time.Second)
	c.Attempt(parallel).AssertFailed()
	c.Attempt(first).AssertFailed()
	c.Attempt(second).AssertFailed()
	c.Attempt(second).AssertDeleted()
	c.AssertDatabaseHas("admin_task_logs", db.Values{"task_id": 1, "status": "waiting"})
	c.AssertDatabaseHas("admin_task_logs", db.Values{"task_id": 3, "status": "waiting"})
}

func TestQueuedTaskWorkers(t *testing.T) {
	c := operationsClient(t, "database").Freeze()
	ctx := c.Context()
	for _, name := range []string{"first", "other"} {
		task := models.AdminTask{Name: name, Method: "GET", URL: "http://localhost", Timeout: 1, Overlap: "queue"}
		if err := model.Create(ctx, &task); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []int64{1, 1, 2} {
		if _, err := jobs.DispatchTask(ctx, id, true); err != nil {
			t.Fatal(err)
		}
	}
	worker, err := queue.From(ctx).Worker("database")
	if err != nil {
		t.Fatal(err)
	}
	// Hold the first reservation while another worker processes the remaining jobs.
	first, err := worker.Reserve(ctx, []string{"parallel"})
	if err != nil || first == nil {
		t.Fatalf("reserve first job: %v", err)
	}
	c.Command("queue:work --queue=parallel --stop-when-empty").AssertSuccessful()
	c.AssertDatabaseHas("admin_task_logs", db.Values{"id": 2, "status": "waiting"})
	c.AssertDatabaseHas("admin_task_logs", db.Values{"id": 3, "status": "failed", "error": "仅支持公网请求"})
	if result, err := worker.Process(ctx, first); err != nil || result.Outcome != queue.Failed {
		t.Fatalf("first attempt: %+v, %v", result, err)
	}
	c.Travel(time.Second)
	c.Command("queue:work --queue=parallel --stop-when-empty").AssertSuccessful()
	c.AssertDatabaseCount("jobs", 0).AssertDatabaseCount("failed_jobs", 3)
	c.AssertDatabaseHas("admin_task_logs", db.Values{"id": 2, "status": "failed"})
}

func TestInterruptedTaskRuns(t *testing.T) {
	c := operationsClient(t, "database")
	ctx := c.Context()
	for _, status := range []string{"waiting", "running"} {
		log := models.AdminTaskLog{TaskID: 1, Name: "daily", Status: status, StartedAt: 1, CreatedAt: 1}
		if err := model.Create(ctx, &log); err != nil {
			t.Fatal(err)
		}
	}
	if err := jobs.ExpireTaskRuns(ctx); err != nil {
		t.Fatal(err)
	}
	c.AssertDatabaseHas("admin_task_logs", db.Values{"id": 1, "status": "failed"})
	c.AssertDatabaseHas("admin_task_logs", db.Values{"id": 2, "status": "failed"})
}

func TestScheduledLogRetention(t *testing.T) {
	opts := laravel.Options{Packages: []laravel.Package{operationsPackage{}}, Drivers: []db.Driver{sqlite.Driver}}
	c := laraveltest.New(t, opts, laraveltest.Env(map[string]string{
		"APP_ENV": "testing", "DATABASE_URL": "sqlite::memory:", "CACHE_STORE": "memory", "QUEUE_CONNECTION": "sync", "ADMIN_LOG_RETENTION_DAYS": "30",
	}))
	c.Command("migrate --force").AssertSuccessful()
	c.Command("schedule:list").AssertSuccessful().AssertOutputContains("admin:prune-logs")
	now := time.Date(2030, 7, 8, 3, 0, 0, 0, time.UTC)
	c.TravelTo(now)
	cutoff := now.AddDate(0, 0, -30).Unix()
	logs := make([]models.AdminTaskLog, 1002)
	for i := range logs {
		logs[i] = models.AdminTaskLog{TaskID: 1, Name: "daily", Status: "success", CreatedAt: cutoff - 1}
	}
	logs[0].CreatedAt = cutoff
	if err := model.InsertMany(c.Context(), logs); err != nil {
		t.Fatal(err)
	}
	c.Command("schedule:run").AssertSuccessful()
	c.AssertDatabaseCount("admin_task_logs", 1).AssertDatabaseHas("admin_task_logs", db.Values{"created_at": cutoff})
}

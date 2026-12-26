package commands

import (
	"context"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/schedule"
	"go.laravel.com/schema"
	"go.laravel.com/storage"

	"github.com/dawnim/laravel-go-server/database/migrations"
	"github.com/dawnim/laravel-go-server/jobs"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

type operationsPackage struct{}

func (operationsPackage) Register(r *laravel.Registrar) error {
	RegisterOperations(r, nil)
	r.Migrations(migrations.All...)
	return nil
}

func operationsClient(t *testing.T, dsn string) *laraveltest.Client {
	t.Helper()
	base := t.TempDir()
	env := config.NewEnv(map[string]string{
		"APP_BASE_PATH": base, "APP_ENV": "testing", "CACHE_STORE": "memory", "APP_KEY": crypt.GenerateKey(crypt.AES256CBC),
		"QUEUE_CONNECTION": "sync", "DATABASE_URL": dsn,
	})
	options := laravel.Options{Packages: []laravel.Package{operationsPackage{}}, Env: env, Drivers: []db.Driver{sqlite.Driver, mysql.Driver, postgres.Driver},
		Schedule: func(ctx context.Context, s *schedule.Schedule) {
			s.Call("business:weekly", func(context.Context) error { return nil }).Weekly()
		}}
	c := laraveltest.New(t, options)
	if tables, err := schema.Tables(c.Context()); err != nil || len(tables) != 0 {
		t.Fatalf("only an empty dedicated test database is allowed: %v", err)
	}
	c.Command("migrate --force").AssertSuccessful()
	return c
}

func TestTaskScheduleAndPublicTargets(t *testing.T) {
	c := operationsClient(t, "sqlite::memory:")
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
	if err != nil || len(items) != 3 {
		t.Fatalf("task sources: %+v, %v", items, err)
	}
	var calls int
	for range 2 {
		if err := claim(ctx, "admin_tasks", task.ID, 1, task.Cron, task.Timezone, func() error { calls++; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("same window dispatched %d times", calls)
	}
	if err := dispatchDue(ctx); err != nil {
		t.Fatal(err)
	}
	c.AssertDatabaseCount("admin_task_logs", 0)
}

func TestBackupRestoreRoundTrip(t *testing.T) {
	dsn := os.Getenv("ADMIN_BACKUP_TEST_URL")
	if dsn == "" {
		if _, err := exec.LookPath("sqlite3"); err != nil {
			t.Skip("sqlite3 is not installed")
		}
		dsn = "sqlite:" + filepath.Join(t.TempDir(), "source.sqlite")
	} else {
		u, err := url.Parse(dsn)
		if err != nil || u.Hostname() != "127.0.0.1" || !strings.HasPrefix(u.Path, "/backup_test_") {
			t.Fatal("dedicated localhost backup_test_* database required")
		}
	}
	c := operationsClient(t, dsn)
	ctx := c.Context()
	plan := models.AdminBackupPlan{Name: "example", Connection: "default", Disk: "local", Time: "02:00", Timezone: "Asia/Shanghai", Daily: 7, Weekly: 4}
	if err := services.ValidatePlan(ctx, &plan); err != nil {
		t.Fatal(err)
	}
	if err := model.Create(ctx, &plan); err != nil {
		t.Fatal(err)
	}
	if err := dispatchDue(ctx); err != nil {
		t.Fatal(err)
	}
	if rows, err := services.Backups(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("disabled plans should not run: %v", err)
	}
	b, err := jobs.StartBackup(ctx, plan, 7)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := services.Backups(ctx)
	if err != nil || len(rows) != 1 || rows[0].Status != "success" || !rows[0].Weekly || rows[0].Size == 0 {
		t.Fatalf("missing archive: %+v %v", rows, err)
	}
	t.Logf("created private %s archive (%d bytes)", rows[0].Dialect, rows[0].Size)
	disk := storage.From(ctx).Disk("local")
	root := "admin/backups/testing/"
	archive := root + "archives/" + b.ID + ".enc"
	data, err := disk.Get(ctx, archive)
	if err != nil || strings.Contains(string(data), "admin_backup_plans") {
		t.Fatalf("expected ciphertext: %v", err)
	}
	if _, err := db.Table("admin_backup_plans").WhereEq("id", plan.ID).Update(ctx, db.Values{"name": "changed"}); err != nil {
		t.Fatal(err)
	}
	if err := disk.Put(ctx, archive, data[:len(data)-1]); err != nil {
		t.Fatal(err)
	}
	if _, err := jobs.StartRestore(ctx, b.ID, 7); err == nil {
		t.Fatal("corrupt archive restored")
	}
	c.AssertDatabaseHas("admin_backup_plans", db.Values{"name": "changed"})
	if err := disk.Put(ctx, archive, data); err != nil {
		t.Fatal(err)
	}
	if _, err := jobs.StartRestore(ctx, b.ID, 7); err != nil {
		t.Fatal(err)
	}
	c.AssertDatabaseHas("admin_backup_plans", db.Values{"name": "example"})
	if busy, err := cache.Has(ctx, services.TempRestoring); busy || err != nil {
		t.Fatalf("restore flag leaked: %v", err)
	}
	current, err := services.FindBackup(ctx, b.ID)
	if err != nil || current.RestoreStatus != "success" || current.Operator != 7 {
		t.Fatalf("bad restore status: %+v %v", current, err)
	}
	var audits int
	for file, err := range disk.Files(ctx, root+"audit") {
		if err != nil {
			t.Fatal(err)
		}
		data, err := disk.Get(ctx, file)
		if err != nil {
			t.Fatal(err)
		}
		event, err := crypt.Decrypt[services.Manifest](ctx, string(data))
		if err != nil || event.Operator != 7 || event.ID != b.ID {
			t.Fatalf("invalid audit: %v", err)
		}
		audits++
	}
	if audits != 6 {
		t.Fatalf("expected queued/running/result for both attempts, got %d", audits)
	}
	if err := current.QueueRestore(ctx, 7); err != nil {
		t.Fatal(err)
	}
	if _, err := jobs.StartRestore(ctx, b.ID, 7); err == nil {
		t.Fatal("duplicate restore queued")
	}
	if err := current.Finish(ctx, true, errors.New("cancelled test")); err == nil {
		t.Fatal("cancel result")
	}
}

func TestRestoreUpgradesLegacyBackupBeforeReplacingDatabase(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 is not installed")
	}
	c := operationsClient(t, "sqlite:"+filepath.Join(t.TempDir(), "upgrade.sqlite"))
	ctx := c.Context()
	plan := models.AdminBackupPlan{Name: "old", Connection: "default", Disk: "local", Timezone: "Asia/Shanghai", Daily: 7}
	backup, err := jobs.StartBackup(ctx, plan, 1)
	if err != nil {
		t.Fatal(err)
	}
	// 备份时没有宿主迁移清单，当前库已经有新表和新数据。
	if err := model.Create(ctx, &models.AdminDepartment{Name: "当前数据", Code: "current", Status: 1}); err != nil {
		t.Fatal(err)
	}
	migration := db.Migration{Name: "2026_12_28_create_example", Run: func(ctx context.Context) error {
		return schema.Create(ctx, "example", func(table *schema.Blueprint) { table.ID() })
	}}
	if err := migration.Run(ctx); err != nil {
		t.Fatal(err)
	}
	ops := laravel.ServicesOf[*services.Operations](ctx)
	ops.Application = func() laravel.Options {
		return laravel.Options{Drivers: []db.Driver{sqlite.Driver}, Packages: []laravel.Package{operationsPackage{}}, Migrations: []db.Migration{migration}}
	}
	create := migration.Run
	migration.Run = func(ctx context.Context) error {
		_, err := db.Exec(ctx, "SELECT missing FROM admin_settings")
		return err
	}
	if _, err := jobs.StartRestore(ctx, backup.ID, 1); err == nil || !strings.Contains(err.Error(), "未覆盖") || strings.Contains(err.Error(), "SELECT") {
		t.Fatalf("升级失败时应保留当前数据且不暴露 SQL: %v", err)
	}
	c.AssertDatabaseHas("admin_departments", db.Values{"code": "current"})
	migration.Run = create
	if err := cache.Put(ctx, services.TempSettings, "stale", time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := jobs.StartRestore(ctx, backup.ID, 1); err != nil {
		t.Fatal(err)
	}
	c.AssertDatabaseCount("admin_departments", 0).AssertDatabaseCount("example", 0)
	c.AssertDatabaseHas("migrations", db.Values{"migration": migration.Name})
	if cached, err := cache.Has(ctx, services.TempSettings); err != nil || cached {
		t.Fatalf("旧设置缓存未清理: %v", err)
	}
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

package commands_test

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"

	admin "github.com/dawnim/laravel-go-server"
	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func TestOperationsHTTP(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 is not installed")
	}
	base := t.TempDir()
	type data = map[string]any
	options := laravel.Options{Packages: []laravel.Package{admin.New()}, Drivers: []db.Driver{sqlite.Driver},
		Env: config.NewEnv(map[string]string{
			"APP_BASE_PATH": base, "APP_ENV": "testing", "BCRYPT_ROUNDS": "4", "APP_KEY": crypt.GenerateKey(crypt.AES256CBC),
			"CACHE_STORE": "memory", "SESSION_DRIVER": "memory", "QUEUE_CONNECTION": "sync", "BROADCAST_CONNECTION": "discard",
			"DATABASE_URL":   "sqlite:" + filepath.Join(base, "app.sqlite"),
			"ADMIN_USERNAME": "manager", "ADMIN_PASSWORD": "temporary-password",
		})}
	guest := laraveltest.New(t, options)
	guest.Command("migrate --force").AssertSuccessful()
	guest.Command("db:seed admin:defaults").AssertSuccessful()
	login := func(username string) *laraveltest.Client {
		token := guest.PostJSON("/admin/login", data{"username": username, "password": "temporary-password"}).AssertOK().JSON[struct {
			Data struct {
				Token string `json:"token"`
			} `json:"data"`
		}]().Data.Token
		return guest.WithToken(token)
	}
	manager := login("manager")
	manager.GetJSON("/admin/tasks").AssertOK()
	manager.PostJSON("/admin/tasks", data{"name": "test", "method": "GET", "url": "http://localhost:8000"}).AssertStatus(422)
	const target = "https://example.org/webhook-private?token=route-private"
	const params = `{"key":"body-private"}`
	manager.PostJSON("/admin/tasks", data{"name": "daily", "method": "GET", "url": target, "params": params}).AssertOK()
	manager.GetJSON("/admin/tasks").AssertOK().AssertSee("example.org").AssertDontSee("body-private").AssertDontSee("route-private").AssertDontSee("webhook-private")
	manager.GetJSON("/admin/tasks/1").AssertOK().AssertJSONPath("data.url", target).AssertJSONPath("data.params", params)
	manager.GetJSON("/admin/tasks/logs").AssertOK().AssertJSONPath("data.total", 0)
	manager.PostJSON("/admin/backups/plans", data{"name": "private", "disk": "public"}).AssertStatus(422)
	manager.PostJSON("/admin/backups/plans", data{"name": "private"}).AssertOK().AssertJSONPath("data.daily", 7).AssertJSONPath("data.weekly", 4).AssertJSONPath("data.enabled", false)
	manager.PostJSON("/admin/users", data{"username": "reader", "name": "reader", "password": "temporary-password"}).AssertOK()
	reader := login("reader")
	reader.GetJSON("/admin/tasks").AssertStatus(403)
	reader.GetJSON("/admin/backups").AssertStatus(403)
	const plan = "/admin/backups/plans/1"
	guest.PatchJSON(plan, data{"enabled": true}).AssertStatus(401)
	reader.PatchJSON(plan, data{"enabled": true}).AssertStatus(403)
	manager.PatchJSON(plan, data{}).AssertStatus(422)
	manager.PatchJSON(plan, data{"enabled": true}).AssertOK().AssertJSONPath("data.enabled", true).AssertJSONPath("data.name", "private")
	type logPage struct {
		Data handlers.Page[models.AdminOperationSummary] `json:"data"`
	}
	log := manager.GetJSON("/admin/operation-logs").AssertOK().AssertJSONPath("data.items.0.resource", "backups").JSON[logPage]().Data.Items[0]
	manager.GetJSON(fmt.Sprintf("/admin/operation-logs/%d", log.ID)).AssertOK().AssertJSONPath("data.before.enabled", false).AssertJSONPath("data.after.enabled", true)
	if next, err := db.Table("admin_backup_plans").WhereEq("id", 1).Value[int64](manager.Context(), "next_at"); err != nil || next <= 0 {
		t.Fatalf("expected next run after enabling backup, got %d: %v", next, err)
	}
	manager.PatchJSON(plan, data{"enabled": false}).AssertOK().AssertJSONPath("data.enabled", false).AssertJSONPath("data.next_at", 0).AssertJSONPath("data.weekly", 4)
	backup := manager.PostJSON("/admin/backups/plans/1/run", data{}).AssertOK().JSON[struct {
		Data services.Backup `json:"data"`
	}]().Data
	manager.GetJSON("/admin/backups").AssertOK().AssertJSONPath("data.items.0.status", "success").AssertJSONMissingPath("data.items.0.token")
	manager.DeleteJSON("/admin/tasks/1").AssertOK()
	log = manager.GetJSON("/admin/operation-logs").AssertOK().JSON[logPage]().Data.Items[0]
	manager.GetJSON(fmt.Sprintf("/admin/operation-logs/%d", log.ID)).AssertOK().AssertSee("example.org").AssertDontSee("route-private").AssertDontSee("body-private").AssertDontSee("webhook-private")
	path := "/admin/backups/" + backup.ID + "/restore"
	guest.PostJSON(path, data{"confirm": true}).AssertStatus(401)
	reader.PostJSON(path, data{"confirm": true}).AssertStatus(403)
	manager.PostJSON(path, data{}).AssertStatus(422)
	manager.GetJSON("/admin/tasks/1").AssertStatus(404)
	manager.PostJSON(path, data{"confirm": true}).AssertOK()
	manager.GetJSON("/admin/tasks/1").AssertOK().AssertJSONPath("data.name", "daily")
	manager.GetJSON("/admin/backups").AssertOK().AssertJSONPath("data.items.0.restore_status", "success")
	if err := cache.Put(manager.Context(), services.TempRestoring, "testing", time.Minute); err != nil {
		t.Fatal(err)
	}
	manager.DeleteJSON("/admin/tasks/1").AssertStatus(503)
	manager.GetJSON("/admin/backups").AssertStatus(503).AssertHeader("Retry-After", "5")
	guest.GetJSON("/admin/site").AssertStatus(503)
}

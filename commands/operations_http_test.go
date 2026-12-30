package commands_test

import (
	"fmt"
	"path/filepath"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"

	admin "github.com/dawnim/laravel-go-server"
	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
)

func TestOperationsHTTP(t *testing.T) {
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
	manager.GetJSON("/admin/tasks/1").AssertOK().AssertJSONPath("data.url", target).AssertJSONPath("data.params", params).AssertJSONPath("data.overlap", "skip")
	manager.PostJSON("/admin/tasks", data{"name": "daily", "method": "GET", "url": target, "overlap": "unknown"}).AssertStatus(422)
	manager.GetJSON("/admin/tasks/logs").AssertOK().AssertJSONPath("data.total", 0)
	manager.PostJSON("/admin/users", data{"username": "reader", "name": "reader", "password": "temporary-password"}).AssertOK()
	reader := login("reader")
	reader.GetJSON("/admin/tasks").AssertStatus(403)
	type logPage struct {
		Data handlers.Page[models.AdminOperationSummary] `json:"data"`
	}
	manager.DeleteJSON("/admin/tasks/1").AssertOK()
	log := manager.GetJSON("/admin/operation-logs").AssertOK().JSON[logPage]().Data.Items[0]
	manager.GetJSON(fmt.Sprintf("/admin/operation-logs/%d", log.ID)).AssertOK().AssertSee("example.org").AssertDontSee("route-private").AssertDontSee("body-private").AssertDontSee("webhook-private")
	manager.GetJSON("/admin/tasks/1").AssertStatus(404)
}

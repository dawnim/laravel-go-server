package databases_test

import (
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"

	admin "github.com/dawnim/laravel-go-server"
)

func TestSQLiteStructureOmitsUnavailableStatistics(t *testing.T) {
	guest := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{admin.New()}, Drivers: []db.Driver{sqlite.Driver}}, laraveltest.Env(map[string]string{
		"APP_ENV": "testing", "DATABASE_URL": "sqlite::memory:", "BCRYPT_ROUNDS": "4", "ADMIN_USERNAME": "owner", "ADMIN_PASSWORD": "temporary-password",
		"CACHE_STORE": "memory", "QUEUE_CONNECTION": "sync", "SESSION_DRIVER": "memory", "BROADCAST_CONNECTION": "discard",
	}), laraveltest.RefreshDatabase).Seed("admin:defaults")
	path := "/admin/database/admin_users"
	guest.GetJSON("/admin/database").AssertStatus(401)
	guest.GetJSON(path).AssertStatus(401)
	res := guest.PostJSON("/admin/login", map[string]any{"username": "owner", "password": "temporary-password"}).AssertOK()
	user := guest.WithToken(res.JSON[struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}]().Data.Token)
	user.GetJSON("/admin/database").AssertOK().AssertSee("admin_users").AssertSee("admin_operation_logs").AssertJSONPath("data.dialect", "sqlite")
	user.GetJSON(path).AssertOK().AssertSee("username").AssertJSONMissingPath("data.stats")
	user.GetJSON("/admin/database/unknown_table").AssertStatus(404)
}

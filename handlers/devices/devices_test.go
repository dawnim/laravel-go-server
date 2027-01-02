package devices_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	admin "github.com/dawnim/laravel-go-server"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func TestDeviceReports(t *testing.T) {
	dir := t.TempDir()
	app := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{admin.New()}, Drivers: []db.Driver{sqlite.Driver}}, laraveltest.Env(map[string]string{
		"APP_ENV": "testing", "APP_URL": "https://devices.test", "APP_BASE_PATH": dir, "DATABASE_URL": "sqlite::memory:", "CACHE_STORE": "memory", "SESSION_DRIVER": "memory", "QUEUE_CONNECTION": "sync", "BROADCAST_CONNECTION": "discard",
	}), laraveltest.RefreshDatabase).Freeze()
	ctx := app.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	user := models.AdminUser{Username: "operator", Name: "op", Status: 1, SuperAdmin: true, RoleIDs: db.NewJSON([]int64{}), PositionIDs: db.NewJSON([]int64{})}
	must(model.Create(ctx, &user))
	token, err := services.StartSession(ctx, user.ID, true)
	must(err)
	c := app.WithToken(token)
	const base = "/admin/devices"
	c.GetJSON(base+"/overview").AssertOK().AssertJSONPath("data.total", 0).AssertJSONCount("data.trend", 30)
	c.GetJSON(base).AssertOK().AssertJSONCount("data.items", 0)
	today := date.StartOfDay(app.Now())
	const key = "cbf4403d-c1ec-4df0-83f7-1378d352c531"
	old := models.AdminDevice{DeviceKey: key, Platform: "android", Channel: "official", Model: "SM-G986U", OSVersion: "13", AppVersion: "1.1.10", ResourceVersion: "1.1.11", ActivatedAt: today.AddDate(0, 0, -30).Unix(), LastActiveAt: today.Unix()}
	other := models.AdminDevice{DeviceKey: key, Platform: "pwa", ActivatedAt: today.AddDate(0, 0, -1).Unix(), LastActiveAt: today.AddDate(0, 0, -1).Unix()}
	fresh := models.AdminDevice{DeviceKey: "2be66cbe-bad2-4a28-95f8-a137d9bf88bd", Platform: "android", Channel: "official", AppVersion: "1.1.8", ActivatedAt: today.Unix(), LastActiveAt: today.Unix()}
	for _, row := range []*models.AdminDevice{&old, &other, &fresh} {
		must(model.Create(ctx, row))
	}
	for id, days := range map[int64][]int{old.ID: {30, 29, 0}, other.ID: {1}, fresh.ID: {0}} {
		for _, daysAgo := range days {
			must(db.Table("admin_device_days").Insert(ctx, db.Values{"device_id": id, "active_date": today.AddDate(0, 0, -daysAgo).Format(time.DateOnly)}))
		}
	}
	must(services.SaveGroup(ctx, "app_update", db.NewJSON(map[string]any{"enabled": true, "android_latest": "1.1.9"})))
	updates := filepath.Join(dir, "public", "updates")
	must(os.MkdirAll(updates, 0700))
	must(os.WriteFile(filepath.Join(updates, "manifest.json"), []byte(`{"site":"https://devices.test","native":"1.1.10","version":"1.1.11"}`), 0600))
	c.GetJSON(base+"/overview?summary=1").AssertOK().AssertJSONPath("data.total", 3).AssertJSONPath("data.active", 2).
		AssertJSONPath("data.activated", 1).AssertJSONPath("data.weekly", 3).AssertJSONPath("data.monthly", 3).AssertJSONMissingPath("data.trend")
	c.GetJSON(base+"/overview?channel=official&platform=android&days=1").AssertOK().AssertJSONPath("data.total", 2).
		AssertJSONPath("data.trend.0.active", 2).AssertJSONPath("data.trend.0.activated", 1).AssertJSONPath("data.models.0.name", "SM-G986U").
		AssertJSONPath("data.coverage.0.total", 2).AssertJSONPath("data.coverage.0.updated", 1).
		AssertJSONPath("data.coverage.1.resource", true).AssertJSONPath("data.coverage.1.total", 1).AssertJSONPath("data.coverage.1.updated", 1)
	must(os.WriteFile(filepath.Join(updates, "manifest.json"), []byte(`{"site":"https://other.test","native":"1.1.10","version":"1.1.11"}`), 0600))
	c.GetJSON(base+"/overview").AssertOK().AssertJSONPath("data.coverage.0.updated", 1).AssertJSONMissingPath("data.coverage.1")
	c.GetJSON(base+"/retention?days=31").AssertOK().AssertJSONPath("data.items.30.total", 1).AssertJSONPath("data.items.30.day1", 1).
		AssertJSONPath("data.items.30.day3", 0).AssertJSONPath("data.items.30.day30", 1).
		AssertJSONPath("data.items.1.day1", 0).AssertJSONPath("data.items.0.day1", nil)

	must(model.Create(ctx, &models.AdminDeviceUser{UserID: 42, DeviceID: old.ID, LoginCount: 2}))
	must(model.Create(ctx, &models.AdminClientError{DeviceID: old.ID, ActiveDate: today.Format(time.DateOnly), AppVersion: "1.1.5", ErrorCode: "location_timeout", Occurrences: 3, LastAt: app.Now().Unix()}))
	hooks := laravel.ServicesOf[*services.DeviceUsers](ctx)
	hooks.Resolve = func(_ context.Context, number string) (int64, error) {
		if number == "302019" {
			return 42, nil
		}
		return 0, nil
	}
	hooks.Lookup = func(_ context.Context, id int64, ids []int64) (map[int64]services.DeviceAccount, error) {
		return map[int64]services.DeviceAccount{42: {Name: "Reader", UniqueID: "302019", Active: true}}, nil
	}
	c.GetJSON(base+"?keyword=sm-g&unique_id=302019").AssertOK().AssertJSONPath("data.total", 1).AssertJSONPath("data.items.0.user_count", 1).
		AssertJSONPath("data.items.0.identifier", "cbf4…c531").AssertDontSee(key)
	c.GetJSON(base+"?unique_id=missing").AssertOK().AssertJSONCount("data.items", 0)
	c.GetJSON(base+"/1").AssertOK().AssertDontSee(key).AssertJSONCount("data.days", 2).
		AssertJSONPath("data.users.0.unique_id", "302019").AssertJSONPath("data.users.0.login_count", 2).AssertJSONMissingPath("data.users.0.user_id")
	c.GetJSON(base+"/1/identifier").AssertOK().AssertHeader("Cache-Control", "no-store").AssertJSONPath("data.device_key", key)
	c.GetJSON(base+"/errors?device_id=1&app_version=1.1.5&error_code=location_timeout").AssertOK().
		AssertJSONPath("data.total", 1).AssertJSONPath("data.items.0.occurrences", 3).AssertJSONPath("data.items.0.os_version", "13").AssertDontSee(key)
	c.GetJSON(base+"/errors?app_version=1.1.10").AssertOK().AssertJSONCount("data.items", 0)

	for _, grant := range []string{"detail", "errors"} {
		role := models.AdminRole{Name: grant, Code: grant, Scope: "all", Status: 1, DepartmentIDs: db.NewJSON([]int64{}), Permissions: db.NewJSON([]string{"admin.devices.index", "admin.devices." + grant})}
		must(model.Create(ctx, &role))
		reader := models.AdminUser{Username: grant, Name: grant, Status: 1, RoleIDs: db.NewJSON([]int64{role.ID}), PositionIDs: db.NewJSON([]int64{})}
		must(model.Create(ctx, &reader))
		token, err := services.StartSession(ctx, reader.ID, true)
		must(err)
		client := app.WithToken(token)
		client.GetJSON(base+"/overview?summary=1").AssertOK().AssertJSONPath("data.access."+grant, true).AssertJSONPath("data.access.identifier", false)
		client.GetJSON(base + "/1/identifier").AssertStatus(403).AssertDontSee(key)
		if grant == "detail" {
			client.GetJSON(base + "/1").AssertOK().AssertDontSee(key)
			client.GetJSON(base + "/errors").AssertStatus(403)
		} else {
			client.GetJSON(base).AssertStatus(403)
			client.GetJSON(base + "/errors").AssertOK().AssertDontSee(key)
			client.GetJSON(base + "/errors?unique_id=302019").AssertStatus(403)
		}
	}
}

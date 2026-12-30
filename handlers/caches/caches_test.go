package caches_test

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"

	admin "github.com/dawnim/laravel-go-server"
	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func cacheApp(t *testing.T, store string) (*laraveltest.Client, *miniredis.Miniredis) {
	t.Helper()
	server := miniredis.RunT(t)
	guest := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{admin.New()}, Drivers: []db.Driver{sqlite.Driver}}, laraveltest.Env(map[string]string{
		"APP_ENV": "testing", "DATABASE_URL": "sqlite::memory:", "BCRYPT_ROUNDS": "4", "ADMIN_USERNAME": "owner", "ADMIN_PASSWORD": "temporary-password",
		"CACHE_STORE": store, "CACHE_PREFIX": "test[1]_", "REDIS_URL": "redis://" + server.Addr(), "REDIS_DB": "0", "REDIS_CACHE_DB": "1", "QUEUE_CONNECTION": "sync", "SESSION_DRIVER": "memory", "BROADCAST_CONNECTION": "discard",
	}), laraveltest.RefreshDatabase).Seed("admin:defaults")
	return guest, server
}

func login(guest *laraveltest.Client, name string) *laraveltest.Client {
	res := guest.PostJSON("/admin/login", map[string]any{"username": name, "password": "temporary-password"}).AssertOK()
	return guest.WithToken(res.JSON[struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}]().Data.Token)
}

func TestCacheMetadataIsScopedAndDoesNotExposeValues(t *testing.T) {
	guest, server := cacheApp(t, "redis")
	url := "/admin/cache?name=worker&cursor=0"
	guest.GetJSON(url).AssertStatus(401)
	user := login(guest, "owner")
	const key = "test[1]_admin:testing:queues:workers"
	for _, k := range []string{key, "test1_admin:testing:queues:other", "test[1]_admin:local:queues:other", "test[1]_admin:login:secret"} {
		if err := server.Set(k, "sensitive"); err != nil {
			t.Fatal(err)
		}
		server.SetTTL(k, time.Minute)
	}
	user.GetJSON(url).AssertOK().AssertJSONPath("data.items.0.key", "admin:testing:queues:workers").AssertJSONPath("data.items.0.ttl", 60).AssertDontSee("sensitive").AssertDontSee("other").AssertDontSee("secret")
	user.GetJSON("/admin/cache?name=login").AssertStatus(403)
	user.GetJSON("/admin/cache?name=captcha").AssertStatus(403)
	user.DeleteJSON("/admin/cache/worker").AssertStatus(403)
	if !server.Exists(key) {
		t.Fatal("protected key was cleared")
	}
	user.GetJSON("/admin/cache/worker?key=admin:testing:queues:workers").AssertStatus(403)
	user.DeleteJSON("/admin/cache/application?key=admin:testing:queues:workers").AssertStatus(403)
	user.PostJSON("/admin/cache/application?key=app:cache:production:a", map[string]any{"value": "bad"}).AssertStatus(403)
	const endpoint = "/admin/cache/application?key=app:cache:testing:banner"
	const physical = "test[1]_app:cache:testing:banner"
	data := map[string]any{"value": `{"text":"one"}`, "ttl": 120}
	user.PostJSON(endpoint, data).AssertOK()
	user.PostJSON(endpoint, data).AssertStatus(409)
	user.GetJSON(endpoint).AssertOK().AssertJSONPath("data.value", data["value"]).AssertJSONPath("data.ttl", 120)
	edit := map[string]any{"previous": data["value"], "value": "invalid", "ttl": -1}
	user.PatchJSON(endpoint, edit).AssertStatus(422)
	edit["value"] = `{"text":"two"}`
	user.PatchJSON(endpoint, edit).AssertOK()
	user.PatchJSON(endpoint, edit).AssertStatus(409)
	user.GetJSON(endpoint).AssertOK().AssertJSONPath("data.value", edit["value"]).AssertJSONPath("data.ttl", 120)
	if server.DB(1).TTL(physical) != 2*time.Minute {
		t.Fatal("expiration changed")
	}
	user.DeleteJSON(endpoint).AssertOK()
	user.GetJSON(endpoint).AssertStatus(404)
	user.PatchJSON(endpoint, edit).AssertStatus(409)
}

func TestClearCacheRequiresPermissionAndRespectsCatalog(t *testing.T) {
	const path = "/admin/cache"
	guest, server := cacheApp(t, "redis")
	guest.DeleteJSON(path).AssertStatus(401)
	owner := login(guest, "owner")
	role := owner.PostJSON("/admin/roles", map[string]any{"name": "缓存管理", "code": "cache", "permissions": []string{"admin.cache.index"}}).AssertOK().JSON[struct {
		Data struct {
			ID int64 `json:"id"`
		} `json:"data"`
	}]().Data.ID
	owner.PostJSON("/admin/users", map[string]any{"name": "测试", "username": "operator", "password": "temporary-password", "role_ids": []int64{role}}).AssertOK()
	operator := login(guest, "operator")

	store := server.DB(1)
	remove := []string{"test[1]_app:cache:testing:secret-key", "test[1]_app:cache:testing:page:2", "test[1]_admin:settings"}
	keep := []string{
		"test1_app:cache:testing:other", "test[1]_app:cache:production:other", "test[1]_app:cache:testing:",
		"other_admin:settings", "test[1]_admin:settings:other", "test[1]_admin:login:ip", "test[1]_admin:captcha:id",
		"test[1]_admin:lock:task:1", "test[1]_admin:testing:queues:workers", "test[1]_admin:status:1", "queues:{default}", "session:id",
	}
	for _, key := range append(remove, keep...) {
		if err := store.Set(key, "sensitive-value"); err != nil {
			t.Fatal(err)
		}
	}
	if err := server.Set(remove[0], "another-connection"); err != nil {
		t.Fatal(err)
	}
	operator.DeleteJSON(path).AssertStatus(403)
	owner.DeleteJSON(path + "?name=worker").AssertStatus(422)
	for _, key := range remove {
		if !store.Exists(key) {
			t.Fatalf("cleared without authorization: %s", key)
		}
	}
	owner.PatchJSON("/admin/roles/"+strconv.FormatInt(role, 10), map[string]any{"permissions": []string{"admin.cache.index", "admin.cache.destroy"}}).AssertOK()
	operator.DeleteJSON(path).AssertOK().AssertDontSee("sensitive-value")
	for _, key := range remove {
		if store.Exists(key) {
			t.Fatalf("cache remains: %s", key)
		}
	}
	for _, key := range keep {
		if !store.Exists(key) {
			t.Fatalf("protected key was cleared: %s", key)
		}
	}
	if !server.Exists(remove[0]) {
		t.Fatal("default connection was cleared")
	}
	log := owner.GetJSON("/admin/operation-logs?keyword=cache").AssertOK().
		AssertJSONPath("data.items.0.username", "operator").AssertJSONPath("data.items.0.action", "destroy").JSON[struct {
		Data handlers.Page[models.AdminOperationSummary] `json:"data"`
	}]().Data.Items[0]
	owner.GetJSON(fmt.Sprintf("/admin/operation-logs/%d", log.ID)).AssertOK().
		AssertSee("application").AssertSee("settings").AssertDontSee("sensitive-value").AssertDontSee("secret-key")
	operator.DeleteJSON(path).AssertOK()
}

func TestClearMemoryCacheOnlyForgetsSettings(t *testing.T) {
	guest, server := cacheApp(t, "memory")
	owner := login(guest, "owner")
	ctx := guest.Context()
	const key = "app:cache:testing:banner"
	if err := server.DB(1).Set("test[1]_"+key, "another-store"); err != nil {
		t.Fatal(err)
	}
	if err := cache.Put(ctx, key, "banner", time.Minute); err != nil {
		t.Fatal(err)
	}
	if ok, err := cache.Has(ctx, services.TempSettings); !ok || err != nil {
		t.Fatalf("settings not cached at login: %v", err)
	}
	owner.DeleteJSON("/admin/cache").AssertOK()
	if ok, err := cache.Has(ctx, services.TempSettings); ok || err != nil {
		t.Fatalf("settings not cleared: %v", err)
	}
	if ok, err := cache.Has(ctx, key); !ok || err != nil {
		t.Fatalf("memory cache unexpectedly cleared: %v", err)
	}
	if !server.DB(1).Exists("test[1]_" + key) {
		t.Fatal("inactive Redis store was cleared")
	}
}

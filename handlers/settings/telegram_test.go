package settings_test

import (
	"strconv"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"

	admin "github.com/dawnim/laravel-go-server"
	"github.com/dawnim/laravel-go-server/services"
)

func TestTelegramSettings(t *testing.T) {
	type data = map[string]any
	type created struct {
		Data struct {
			ID int64 `json:"id"`
		} `json:"data"`
	}
	redis := miniredis.RunT(t)
	pkg := admin.New(func(a *admin.Admin) {
		a.TelegramGroups = []services.TelegramGroup{{
			Key: "news", Label: "新闻群",
			Events: []services.Choice{{Value: "daily", Label: "每日资讯"}, {Value: "weekly", Label: "周报"}},
		}}
	})
	app := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{pkg}, Drivers: []db.Driver{sqlite.Driver}}, laraveltest.Env(map[string]string{
		"APP_ENV": "testing", "APP_KEY": crypt.GenerateKey(crypt.AES256CBC), "DATABASE_URL": "sqlite::memory:",
		"CACHE_STORE": "redis", "SESSION_DRIVER": "memory", "QUEUE_CONNECTION": "redis", "REDIS_URL": "redis://" + redis.Addr(), "BROADCAST_CONNECTION": "discard",
		"ADMIN_USERNAME": "owner", "ADMIN_PASSWORD": "temporary-password", "BCRYPT_ROUNDS": "4",
	}), laraveltest.RefreshDatabase).Seed("admin:defaults")
	login := func(user string) *laraveltest.Client {
		res := app.PostJSON("/admin/login", data{"username": user, "password": "temporary-password"}).AssertOK()
		return app.WithToken(res.JSON[struct {
			Data struct {
				Token string `json:"token"`
			} `json:"data"`
		}]().Data.Token)
	}
	owner := login("owner")
	const path, test = "/admin/settings/options", "/admin/settings/test-telegram"
	const token = "12345:TEST_never_echo"
	const discover = "/admin/settings/telegram-chats"
	app.PostJSON(test, data{}).AssertStatus(401)
	app.PostJSON(discover, data{}).AssertStatus(401)
	owner.PostJSON(discover, data{}).AssertStatus(422)
	owner.PostJSON(discover, data{"token": "invalid/token"}).AssertStatus(422).AssertDontSee("invalid/token")
	save := func(values data, status int) {
		t.Helper()
		owner.PutJSON(path, data{"values": values}).AssertStatus(status).AssertDontSee(token)
	}
	save(data{"telegram.enabled": true}, 422)
	save(data{"telegram.enabled": true, "telegram.token": "invalid"}, 422)
	save(data{"telegram.chats": "not a chat"}, 422)
	for _, chat := range []string{"123", "0", "-1,-2", "-9223372036854775809"} {
		save(data{"telegram.news": chat}, 422)
	}
	save(data{"telegram.chats_events": "daily"}, 422)
	save(data{"telegram.news_events": "daily,queues"}, 422)
	owner.GetJSON(path).AssertOK().AssertSee("运维通知群").AssertSee("队列告警").AssertSee("新闻群").AssertSee("每日资讯")
	owner.PutJSON(path, data{
		"values":         data{"telegram.enabled": true, "telegram.token": token, "telegram.chats": "-20， -21, -20", "telegram.news": " -32 ", "telegram.news_events": "daily,daily"},
		"telegram_chats": []data{{"id": "-20", "title": "运维一群"}, {"id": "-32", "title": "海岛新闻"}, {"id": "-99", "title": "不应保存"}},
	}).AssertOK().AssertSee("运维一群").AssertDontSee("不应保存").AssertDontSee(token)
	save(data{"telegram.token": "", "telegram.chats": "-20, -21, -20"}, 200)
	owner.GetJSON(path).AssertOK().AssertDontSee(token).AssertSee("-20,-21").AssertSee("运维一群").AssertSee("海岛新闻")
	targets := func(event string, count int) {
		t.Helper()
		ids, err := services.TelegramTargets(app.Context(), "news", event)
		if err != nil || len(ids) != count || count == 1 && ids[0] != "-32" {
			t.Fatalf("targets for %s: %v, %v", event, ids, err)
		}
	}
	targets("daily", 1)
	targets("weekly", 0)
	owner.GetJSON("/admin/operation-logs").AssertOK().AssertDontSee(token)
	owner.PostJSON(test, data{"chat_id": "-99"}).AssertStatus(422)
	app.AssertDatabaseCount("admin_telegram_messages", 0)
	response := owner.PostJSON(test, data{"chat_id": "-20"}).AssertOK().AssertDontSee(token)
	id := response.JSON[created]().Data.ID
	status := test + "/" + strconv.FormatInt(id, 10)
	owner.GetJSON(status).AssertOK().AssertJSONPath("data.status", "pending").AssertDontSee(token)
	app.AssertDatabaseHas("admin_telegram_messages", db.Values{"id": id, "chat_id": "-20", "bot_id": "12345"})
	app.AssertDatabaseHas("admin_operation_logs", db.Values{"resource_id": id, "action": "test-telegram"})
	guestRole := owner.PostJSON("/admin/roles", data{"name": "tester", "code": "tester", "scope": "self", "permissions": []string{"admin.settings.index", "admin.settings.test-telegram"}}).AssertOK()
	role := guestRole.JSON[created]().Data.ID
	owner.PostJSON("/admin/users", data{"name": "tester", "username": "tester", "password": "temporary-password", "role_ids": []int64{role}}).AssertOK()
	tester := login("tester")
	tester.GetJSON(status).AssertStatus(404)
	tester.PostJSON(discover, data{}).AssertStatus(403)
	tester.PutJSON(path, data{"values": data{"telegram.token": "123:override"}}).AssertStatus(403)
	tester.PostJSON(test, data{"chat_id": "-21"}).AssertOK()
	app.AssertDatabaseCount("admin_telegram_messages", 2)
	save(data{"telegram.chats": "-21"}, 200)
	owner.GetJSON(path).AssertOK().AssertDontSee("运维一群").AssertSee("海岛新闻")
	save(data{"telegram.news_events": ""}, 200)
	targets("daily", 0)
	owner.PostJSON(test, data{"chat_id": "-32"}).AssertOK()
	save(data{"telegram.news": ""}, 200)
	owner.GetJSON(path).AssertOK().AssertDontSee("海岛新闻")
	owner.Travel(2*time.Minute).PostJSON(test, data{"chat_id": "-32"}).AssertStatus(422)
	save(data{"telegram.enabled": false}, 200)
	owner.Travel(2*time.Minute).PostJSON(test, data{"chat_id": "-21"}).AssertStatus(422)
	app.AssertDatabaseCount("admin_telegram_messages", 3)
}

func TestTelegramGroupRegistration(t *testing.T) {
	item := services.Choice{Value: "daily", Label: "每日资讯"}
	for _, group := range []services.TelegramGroup{
		{Key: "token", Label: "群", Events: []services.Choice{item}},
		{Key: "titles", Label: "群", Events: []services.Choice{item}},
		{Key: "chats", Label: "群", Events: []services.Choice{item}},
		{Key: "news", Label: "群", Events: []services.Choice{item, item}},
		{Key: "news", Label: "群"},
	} {
		if err := services.RegisterOptions(new(laravel.Registrar), nil, group); err == nil {
			t.Fatalf("invalid group accepted: %+v", group)
		}
	}
}

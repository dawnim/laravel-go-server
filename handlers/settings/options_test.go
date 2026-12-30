package settings_test

import (
	"encoding/json"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"

	admin "github.com/dawnim/laravel-go-server"
	"github.com/dawnim/laravel-go-server/services"
)

func TestDuplicateStorageKey(t *testing.T) {
	groups := []services.OptionGroup{{Name: "通知", Options: []services.Option{
		{Key: "token", Label: "密钥", Type: "secret"},
		{Key: "custom.token", Label: "说明", Type: "text"},
	}}}
	if err := services.RegisterOptions(new(laravel.Registrar), groups); err == nil {
		t.Fatal("secret and public fields share the same storage path")
	}
}

func TestRegisteredOptions(t *testing.T) {
	type payload = map[string]any
	extension := admin.New(func(a *admin.Admin) {
		a.Options = []services.OptionGroup{{Name: "通知", Options: []services.Option{
			{Key: "notify.sender", Label: "发送方", Type: "text", Default: "系统"},
			{Key: "notify.enabled", Label: "启用", Type: "boolean"},
			{Key: "notify.secret", Label: "密钥", Type: "secret"},
		}}}
	})
	opts := laravel.Options{Packages: []laravel.Package{extension}, Drivers: []db.Driver{sqlite.Driver}}
	guest := laraveltest.New(t, opts, laraveltest.Env(map[string]string{
		"APP_ENV": "testing", "APP_KEY": crypt.GenerateKey(crypt.AES256CBC), "DATABASE_URL": "sqlite::memory:",
		"CACHE_STORE": "memory", "SESSION_DRIVER": "memory", "QUEUE_CONNECTION": "sync", "BROADCAST_CONNECTION": "discard",
		"ADMIN_USERNAME": "owner", "ADMIN_PASSWORD": "temporary-password", "BCRYPT_ROUNDS": "4",
		"FILESYSTEM_DISK": "local", "MAIL_MAILER": "log",
	}), laraveltest.RefreshDatabase, laraveltest.FakeDisk("local")).Seed("admin:defaults")
	login := func(name string) *laraveltest.Client {
		res := guest.PostJSON("/admin/login", payload{"username": name, "password": "temporary-password"}).AssertOK()
		return guest.WithToken(res.JSON[struct {
			Data struct {
				Token string `json:"token"`
			} `json:"data"`
		}]().Data.Token)
	}
	const path = "/admin/settings/options"
	guest.GetJSON(path).AssertStatus(401)
	owner := login("owner")
	owner.GetJSON(path).AssertOK().
		AssertJSONPath("data.0.name", "通知").
		AssertJSONPath("data.0.options.0.value", "系统").
		AssertJSONPath("data.0.options.1.value", false).
		AssertJSONPath("data.0.options.2.configured", false).
		AssertJSONMissingPath("data.0.options.2.value")
	withPermissions := func(name string, permissions ...string) *laraveltest.Client {
		role := owner.PostJSON("/admin/roles", payload{"name": name, "code": name, "scope": "self", "permissions": permissions}).AssertOK().JSON[struct {
			Data struct {
				ID int64 `json:"id"`
			} `json:"data"`
		}]().Data.ID
		owner.PostJSON("/admin/users", payload{"name": name, "username": name, "password": "temporary-password", "role_ids": []int64{role}}).AssertOK()
		return login(name)
	}
	noView := withPermissions("buttons", "admin.settings.update", "admin.settings.test-mail", "admin.settings.manage")
	noView.PutJSON("/admin/settings", payload{"title": "隐藏设置"}).AssertStatus(403)
	noView.PostJSON("/admin/settings/test-mail", payload{"email": "reader@example.org"}).AssertStatus(403)
	noView.PutJSON(path, payload{"values": payload{"notify.sender": "禁止"}}).AssertStatus(403)
	noView.PostJSON("/admin/settings/groups", payload{"code": "group", "name": "禁止"}).AssertStatus(403)
	reader := withPermissions("reader", "admin.settings.index", "admin.alerts.index")
	const probe, mail, rules = "/admin/settings/test-storage", "/admin/settings/test-mail", "/admin/alerts/rules"
	recipient := payload{"email": "reader@example.org"}
	reader.PostJSON(probe, payload{}).AssertStatus(403)
	reader.PostJSON(mail, recipient).AssertStatus(403)
	reader.PostJSON("/admin/settings/test-telegram", payload{"chat_id": "-1"}).AssertStatus(403)
	reader.GetJSON("/admin/settings/test-telegram/1").AssertStatus(403)
	owner.PutJSON(path, payload{"values": payload{"telegram.enabled": true, "telegram.token": "123:test"}}).AssertStatus(422)
	reader.GetJSON(rules).AssertStatus(403)
	reader.PutJSON(rules, payload{}).AssertStatus(403)
	reader.PostJSON("/admin/alerts/preview", payload{}).AssertStatus(403)
	reader.PostJSON("/admin/alerts/1/actions", payload{"status": 2}).AssertStatus(403)

	tester := withPermissions("tester", "admin.settings.index", "admin.settings.test-mail", "admin.settings.test-storage")
	tester.PostJSON(probe, payload{}).AssertOK().AssertJSONPath("data.disk", "local")
	tester.PostJSON(mail, recipient).AssertOK().AssertJSONPath("data", "log")
	tester.PostJSON(probe, payload{"values": payload{"storage.driver": "oss"}}).AssertStatus(403)
	tester.PostJSON(mail, payload{"email": recipient["email"], "values": payload{"mail.driver": "smtp"}}).AssertStatus(403)
	guest.AssertDatabaseCount("admin_mail_logs", 1)
	guest.AssertDatabaseCount("admin_files", 0)
	reader.PutJSON(path, payload{"values": payload{"notify.secret": "bypass"}}).AssertStatus(403)
	owner.PutJSON(path, payload{"values": payload{"notify.enabled": "true"}}).AssertStatus(422)
	owner.PutJSON(path, payload{"values": payload{"unknown": true, "notify.sender": "ignored"}}).AssertStatus(422)
	guest.AssertDatabaseCount("admin_settings", 0)

	const secret = "service-secret-never-echo"
	owner.PutJSON(path, payload{"values": payload{"notify.sender": "业务", "notify.enabled": true, "notify.secret": secret}}).
		AssertOK().AssertDontSee(secret).AssertJSONMissingPath("data.0.options.2.value").AssertJSONPath("data.0.options.2.configured", true)
	guest.AssertDatabaseCount("admin_settings", 1)
	ctx := guest.Context()
	data, err := db.Table("admin_settings").WhereEq("key", "notify").Value[string](ctx, "val")
	var group map[string]any
	if err != nil || json.Unmarshal([]byte(data), &group) != nil {
		t.Fatalf("missing group: %s: %v", data, err)
	}
	stored, _ := group["secret"].(string)
	if stored != secret {
		t.Fatal("secret value differs from saved setting")
	}
	owner.PutJSON(path, payload{"values": payload{"notify.secret": "", "notify.sender": "平台"}}).AssertOK()
	if v, err := services.OptionValue[string](ctx, "notify.secret"); v != secret || err != nil {
		t.Fatalf("empty field changed secret: %v", err)
	}
	if v, err := services.OptionValue[bool](ctx, "notify.enabled"); err != nil || !v {
		t.Fatalf("boolean value was lost: %v", err)
	}
	reader.GetJSON(path).AssertOK().AssertJSONPath("data.0.options.0.value", "平台").AssertJSONPath("data.0.options.1.value", true).AssertDontSee(secret)
	const replacement = "replacement-never-echo"
	owner.PutJSON(path, payload{"values": payload{"notify.secret": replacement}}).AssertOK().AssertDontSee(replacement)
	if v, err := services.OptionValue[string](ctx, "notify.secret"); v != replacement || err != nil {
		t.Fatalf("secret change failed: %v", err)
	}
	owner.GetJSON("/admin/operation-logs").AssertOK().AssertSee("update_options")
	if leaked, err := db.Table("admin_operation_logs").WhereLike("before", "%never-echo%", true).OrWhereLike("after", "%never-echo%", true).Exists(ctx); err != nil || leaked {
		t.Fatalf("sensitive data in audit snapshots or query failed: %v", err)
	}

	t.Run("管理在线分组与配置项", func(t *testing.T) {
		const groups = "/admin/settings/groups"
		revision := func(code string) string {
			t.Helper()
			res := owner.GetJSON(path).AssertOK().AssertDontSee(secret).JSON[struct {
				Data []struct {
					Definition *services.SettingGroup `json:"definition"`
				} `json:"data"`
			}]()
			for _, row := range res.Data {
				if g := row.Definition; g != nil && g.Code == code {
					return g.Revision
				}
			}
			t.Fatalf("未找到在线配置分组 %q", code)
			return ""
		}
		fields := []payload{
			{"key": "mode", "label": "方式", "type": "radio", "choices": []payload{{"label": "默认", "value": "default"}}},
			{"key": "token", "label": "密钥", "type": "secret"},
			{"key": "intro", "label": "简介", "type": "editor"},
		}
		input := payload{"code": "shop", "name": "商城", "fields": fields, "revision": "client"}
		reader.PostJSON(groups, input).AssertStatus(403)
		for _, code := range []string{"site", "notify", "smtp", "_groups", "bad.name"} {
			owner.PostJSON(groups, payload{"code": code, "name": "重复"}).AssertStatus(422)
		}
		owner.PostJSON(groups, input).AssertOK()
		owner.PostJSON(groups, input).AssertStatus(422)
		rev := revision("shop")
		if rev == "" || rev == "client" {
			t.Fatal("创建分组必须使用服务端生成的版本")
		}
		owner.PutJSON(groups+"/shop", input).AssertStatus(409)
		owner.DeleteJSON(groups + "/shop").AssertStatus(409)
		owner.PutJSON(path, payload{"values": payload{"shop.mode": "default"}}).AssertStatus(409)
		input["revision"] = rev
		fields[1]["type"] = "text"
		owner.PutJSON(groups+"/shop", input).AssertStatus(422)
		fields[1]["type"] = "secret"
		fields[2]["type"] = "secret"
		owner.PutJSON(groups+"/shop", input).AssertStatus(422)
		fields[2]["type"] = "editor"
		owner.PutJSON(path, payload{"revision": rev, "values": payload{"shop.mode": "bad"}}).AssertStatus(422)
		owner.PutJSON(path, payload{"revision": rev, "values": payload{"shop.mode": "default", "shop.token": secret, "shop.intro": "<p>简介</p><script>forbidden()</script>"}}).AssertOK().AssertDontSee("forbidden").AssertDontSee(secret)
		choices := fields[0]["choices"]
		fields[0]["choices"] = []payload{{"label": "其他", "value": "other"}}
		owner.PutJSON(groups+"/shop", input).AssertStatus(422)
		fields[0]["choices"] = choices
		fields[2]["type"] = "boolean"
		owner.PutJSON(groups+"/shop", input).AssertStatus(422)
		fields[2]["type"] = "editor"
		fields[1]["previous"] = "missing"
		owner.PutJSON(groups+"/shop", input).AssertStatus(422)
		fields[1]["previous"] = "token"
		fields[1]["key"] = "password"
		fields[0]["key"] = "payment"
		fields[0]["previous"] = "mode"
		input["code"] = "shop2"
		owner.PutJSON(groups+"/shop", input).AssertOK()
		updated := revision("shop2")
		if updated == "" || updated == rev {
			t.Fatal("编辑分组后版本未更新")
		}
		owner.PutJSON(groups+"/shop2", input).AssertStatus(409)
		owner.PutJSON(path, payload{"revision": rev, "values": payload{"shop2.password": "stale"}}).AssertStatus(409)
		owner.DeleteJSON(groups + "/shop2?revision=" + rev).AssertStatus(409)
		if v, err := services.OptionValue[string](ctx, "shop2.payment"); err != nil || v != "default" {
			t.Fatalf("rename lost value %q: %v", v, err)
		}
		if v, err := services.OptionValue[string](ctx, "shop2.password"); err != nil || v != secret {
			t.Fatal("rename lost key")
		}
		reader.GetJSON(path).AssertOK().AssertSee("shop2.payment").AssertDontSee(secret)
		owner.DeleteJSON(groups + "/smtp").AssertStatus(422)
		owner.DeleteJSON(groups + "/shop2?revision=" + updated).AssertOK()
		owner.GetJSON(path).AssertOK().AssertDontSee("shop2.payment")
		owner.PutJSON(path, payload{"values": payload{"shop2.payment": "default"}}).AssertStatus(422)
		owner.GetJSON("/admin/operation-logs").AssertOK().AssertSee("setting-groups").AssertDontSee(secret)
	})

	t.Run("旧分组首次编辑补齐版本", func(t *testing.T) {
		old := []payload{{"code": "legacy", "name": "旧配置", "fields": []payload{{"key": "name", "label": "名称", "type": "text"}}}}
		if err := services.SaveGroup(ctx, "_groups", db.NewJSON(old)); err != nil {
			t.Fatal(err)
		}
		owner.PutJSON(path, payload{"values": payload{"legacy.name": "保留"}}).AssertOK()
		owner.PutJSON("/admin/settings/groups/legacy", old[0]).AssertOK()
		owner.PutJSON(path, payload{"values": payload{"legacy.name": "过期"}}).AssertStatus(409)
		owner.GetJSON(path).AssertOK().AssertSee("保留")
	})
}

package admin_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	admin "github.com/dawnim/laravel-go-server"
	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
)

type payload = map[string]any

func application(t *testing.T, configure ...func(*admin.Admin)) *laraveltest.Client {
	t.Helper()
	opts := laravel.Options{Packages: []laravel.Package{admin.New(configure...)}, Drivers: []db.Driver{sqlite.Driver, mysql.Driver, postgres.Driver}}
	return laraveltest.New(t, opts, laraveltest.Env(map[string]string{
		"APP_ENV": "testing", "APP_DEBUG": "true", "DATABASE_URL": "sqlite::memory:",
		"BCRYPT_ROUNDS": "4", "SESSION_DRIVER": "memory", "QUEUE_CONNECTION": "sync", "CACHE_STORE": "memory",
		"ADMIN_USERNAME": "manager", "ADMIN_PASSWORD": "fresh-test-password", "BROADCAST_CONNECTION": "discard",
		"REVERB_APP_ID": "admin", "REVERB_APP_KEY": "test-key", "REVERB_APP_SECRET": "test-secret",
	}), laraveltest.RefreshDatabase).Seed("admin:defaults")
}

func login(t *testing.T, c *laraveltest.Client, name string) *laraveltest.Client {
	t.Helper()
	response := c.PostJSON("/admin/login", payload{"username": name, "password": "fresh-test-password"}).AssertOK()
	token := response.JSON[struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}]().Data.Token
	if token == "" {
		t.Fatal("missing access token")
	}
	return c.WithToken(token)
}

func add(t *testing.T, c *laraveltest.Client, path string, values payload) int64 {
	t.Helper()
	res := c.PostJSON("/admin/"+path, values).AssertOK().AssertJSONMissingPath("data.password")
	return res.JSON[struct {
		Data struct {
			ID int64 `json:"id"`
		} `json:"data"`
	}]().Data.ID
}

func TestSessionAndChannelIsolation(t *testing.T) {
	c := application(t)
	c.Seed("admin:defaults").AssertDatabaseCount("admin_users", 1)
	c.GetJSON("/admin/me").AssertStatus(401)
	c.PostJSON("/admin/login", payload{"username": "manager", "password": "wrong"}).AssertStatus(401)
	one, two := login(t, c, "manager"), login(t, c, "manager")
	me := one.GetJSON("/admin/me").AssertOK().AssertJSONPath("data.super_admin", true).AssertJSONMissingPath("data.password")
	id := me.JSON[struct {
		Data struct {
			ID int64 `json:"id"`
		} `json:"data"`
	}]().Data.ID
	for channel, status := range map[string]int{fmt.Sprintf("admin.%d", id): 200, fmt.Sprintf("admin.%d", id+1): 403, fmt.Sprintf("user.%d", id): 403} {
		one.PostJSON("/admin/broadcasting/auth", payload{"socket_id": "1.23", "channel_name": "presence-" + channel}).AssertStatus(status)
	}
	one.PostJSON("/admin/logout", payload{}).AssertOK()
	one.GetJSON("/admin/me").AssertStatus(401)
	two.GetJSON("/admin/me").AssertOK()
	two.PutJSON("/admin/password", payload{"old_password": "fresh-test-password", "password": "changed-password"}).AssertOK()
	two.GetJSON("/admin/me").AssertStatus(401)
}

func TestSiteFooterSettings(t *testing.T) {
	guest := application(t)
	owner := login(t, guest, "manager")
	const path = "/admin/settings"
	owner.GetJSON(path).AssertOK().AssertJSONPath("data.site.source_url", "").AssertJSONPath("data.site.hide_project_links", false)
	values := payload{
		"title": "青屿", "captcha": true, "logo": "/logo.svg",
		"copyright": strings.Repeat("青屿", 40), "icp": "京ICP备12345678号", "police": "京公网安备12345678901234号",
		"source_url": "https://example.org/project", "docs_url": "https://example.org/指南#入门", "hide_project_links": true,
	}
	saved := owner.PutJSON(path, values).AssertOK()
	loaded := owner.GetJSON(path).AssertOK()
	for k, v := range values {
		saved.AssertJSONPath("data."+k, v)
		loaded.AssertJSONPath("data.site."+k, v)
	}
	guest.GetJSON("/admin/site").AssertOK().AssertJSONPath("data.logo", "/logo.svg").
		AssertJSONMissingPath("data.captcha").AssertJSONMissingPath("data.source_url")
	for key, limit := range map[string]int{"copyright": 80, "icp": 64, "police": 64} {
		owner.PutJSON(path, payload{"title": "青屿", key: strings.Repeat("字", limit+1)}).
			AssertStatus(422).AssertSee("请检查页脚文字的长度")
	}
	for _, link := range []string{"http://example.org", "//example.org", "https:///docs", "https://admin@example.org", "https://example.org/" + strings.Repeat("a", 493)} {
		owner.PutJSON(path, payload{"title": "青屿", "docs_url": link}).
			AssertStatus(422).AssertSee("请输入有效的 HTTPS 地址")
	}
	owner.GetJSON(path).AssertOK().AssertJSONPath("data.site.captcha", true).AssertJSONPath("data.site.docs_url", values["docs_url"])
	owner.PutJSON(path, payload{"title": "青屿"}).AssertOK()
	owner.GetJSON(path).AssertOK().AssertJSONPath("data.site.docs_url", "").AssertJSONPath("data.site.hide_project_links", false)
}

func TestDirectoryChangesAndScopes(t *testing.T) {
	guest := application(t)
	c := login(t, guest, "manager")
	dept := add(t, c, "departments", payload{"code": "rd", "name": "研发部"})
	child := add(t, c, "departments", payload{"code": "ops", "name": "运维", "parent_id": dept})
	c.PatchJSON(fmt.Sprintf("/admin/departments/%d", dept), payload{"parent_id": child}).AssertStatus(422)
	role := add(t, c, "roles", payload{"code": "review", "name": "审核员", "permissions": []string{"admin.users.index"}, "scope": "self"})
	position := add(t, c, "positions", payload{"name": "主管", "code": "manager"})
	id := add(t, c, "users", payload{"username": "review", "name": "审核员", "password": "fresh-test-password", "department_id": dept, "role_ids": []int64{role}, "position_ids": []int64{position}, "super_admin": true})
	path := fmt.Sprintf("/admin/users/%d", id)
	c.GetJSON(path).AssertOK().AssertJSONPath("data.super_admin", false)
	c.PatchJSON(path, payload{"name": "更新姓名"}).AssertOK().AssertJSONPath("data.username", "review")
	c.GetJSON("/admin/users?keyword=review&per_page=10").AssertOK().AssertJSONPath("data.total", 1).AssertJSONPath("data.items.0.department", "研发部").AssertJSONPath("data.items.0.roles.0", "审核员")
	log := c.GetJSON("/admin/operation-logs").AssertOK().AssertJSONMissingPath("data.items.0.before").AssertJSONMissingPath("data.items.0.after").JSON[struct {
		Data handlers.Page[models.AdminOperationSummary] `json:"data"`
	}]().Data.Items[0]
	c.GetJSON(fmt.Sprintf("/admin/operation-logs/%d", log.ID)).AssertOK().AssertJSONPath("data.before.name", "审核员").AssertJSONPath("data.after.name", "更新姓名").AssertJSONMissingPath("data.after.password")
	c.DeleteJSON(fmt.Sprintf("/admin/positions/%d", position)).AssertStatus(409)
	c.DeleteJSON("/admin/users").AssertStatus(422)
	viewer := login(t, guest, "review")
	viewer.GetJSON("/admin/users").AssertOK().AssertJSONPath("data.total", 1).AssertJSONPath("data.items.0.id", id)
	viewer.GetJSON("/admin/roles").AssertStatus(403)
	viewer.GetJSON(fmt.Sprintf("/admin/operation-logs/%d", log.ID)).AssertForbidden()
	viewer.GetJSON(fmt.Sprintf("/admin/me/operation-logs/%d", log.ID)).AssertNotFound()
	viewer.PatchJSON(path, payload{"status": 2}).AssertStatus(403)
	c.DeleteJSON(path).AssertOK()
	viewer.GetJSON("/admin/me").AssertStatus(401)
	c.DeleteJSON(fmt.Sprintf("/admin/positions?ids=%d", position)).AssertOK()
}

func TestBatchRollbackAndMenuOwnership(t *testing.T) {
	c := login(t, application(t), "manager")
	id := add(t, c, "positions", payload{"name": "市场", "code": "market"})
	c.DeleteJSON(fmt.Sprintf("/admin/positions?ids=%d,%d", id, id+100)).AssertStatus(404)
	c.GetJSON(fmt.Sprintf("/admin/positions/%d", id)).AssertOK()
	c.GetJSON("/admin/menus?all=1").AssertOK().AssertJSONPath("data.0.source", "system")
	c.PostJSON("/admin/menus", payload{"key": "unsafe", "title": "危险地址", "type": "link", "path": "javascript:alert(1)", "status": 1}).AssertStatus(422)
	id = add(t, c, "menus", payload{"key": "reports", "title": "报表", "parent_key": "admin.system", "type": "page", "path": "/reports", "status": 1})
	c.PutJSON(fmt.Sprintf("/admin/menus/%d", id), payload{"key": "renamed", "title": "改名", "type": "page", "path": "/reports", "status": 1}).AssertStatus(422)
	c.DeleteJSON(fmt.Sprintf("/admin/menus/%d", id)).AssertOK()
}

func TestEmptyFields(t *testing.T) {
	c := login(t, application(t), "manager")
	id := add(t, c, "positions", payload{"name": "开发", "code": "dev", "remark": ""})
	path := fmt.Sprintf("/admin/positions/%d", id)
	c.PatchJSON(path, payload{"remark": "测试"}).AssertOK()
	c.PatchJSON(path, payload{"name": "研发"}).AssertOK().AssertJSONPath("data.remark", "测试")
	c.PatchJSON(path, payload{"remark": ""}).AssertOK().AssertJSONPath("data.remark", "")
	add(t, c, "departments", payload{"name": "人事", "code": "hr", "leader": "", "remark": ""})
	add(t, c, "roles", payload{"name": "人事", "code": "hr", "scope": "self", "permissions": []string{}, "department_ids": []int{}, "remark": ""})
	add(t, c, "users", payload{"name": "测试", "username": "test", "email": "", "avatar": "", "phone": "", "password": "fresh-test-password", "position_ids": []int{}, "role_ids": []int{}})
	c.PutJSON("/admin/settings", payload{"title": "后台", "subtitle": "", "logo": "", "captcha": false}).AssertOK()
	c.PutJSON("/admin/settings", payload{"title": "管理系统", "subtitle": "", "logo": "", "captcha": false}).AssertOK()
	c.GetJSON("/admin/site").AssertJSONPath("data.title", "管理系统")
	c.AssertDatabaseCount("admin_settings", 1)
}

func TestDashboard(t *testing.T) {
	guest := application(t).TravelTo(time.Date(2030, 12, 31, 18, 0, 0, 0, time.UTC))
	owner := login(t, guest, "manager")
	add(t, owner, "users", payload{"username": "reader", "name": "读者", "password": "fresh-test-password"})
	reader := login(t, guest, "reader")
	if err := model.InsertMany(owner.Context(), []models.AdminAttachment{
		{FileID: 1, OwnerType: "admin", UserID: 1, Scope: "library", Name: "后台.png"},
		{FileID: 1, OwnerType: "user", UserID: 4, Scope: "library", Name: "前台.png"},
		{FileID: 2, OwnerType: "user", UserID: 4, Scope: "chat", Name: "私聊.png"},
	}); err != nil {
		t.Fatal(err)
	}
	const shanghai = "/admin/dashboard?timezone=Asia%2FShanghai"
	owner.GetJSON(shanghai).AssertOK().AssertJSONPath("data.attachments", 2).
		AssertJSONPath("data.trend.9.logins", 2).AssertJSONPath("data.yearly.0.logins", 2).AssertJSONPath("data.yearly.11.date", "12")
	reader.GetJSON(shanghai).AssertOK().AssertJSONPath("data.attachments", 0).
		AssertJSONPath("data.yearly.0.logins", 1).AssertJSONPath("data.yearly.0.operations", 0)
	owner.GetJSON("/admin/dashboard?timezone=UTC").AssertOK().AssertJSONPath("data.yearly.11.logins", 2)
	login(t, guest, "reader")
	owner.GetJSON(shanghai).AssertOK().AssertJSONPath("data.trend.9.logins", 3).AssertJSONPath("data.yearly.0.logins", 2)
	owner.Travel(61*time.Second).GetJSON(shanghai).AssertOK().AssertJSONPath("data.yearly.0.logins", 3)
}

func TestBoundedListsAndDepartmentTree(t *testing.T) {
	owner := login(t, application(t), "manager")
	entries := make([]models.AdminDepartment, 21)
	logs := make([]models.AdminLoginLog, 21)
	for i := range entries {
		entries[i] = models.AdminDepartment{Name: fmt.Sprint("部门", i), Code: fmt.Sprint("d", i), Status: 1}
		logs[i] = models.AdminLoginLog{UserID: 1, Username: "manager", Status: 1}
	}
	if err := model.InsertMany(owner.Context(), entries); err != nil {
		t.Fatal(err)
	}
	if err := model.InsertMany(owner.Context(), logs); err != nil {
		t.Fatal(err)
	}
	owner.GetJSON("/admin/departments?per_page=0").AssertOK().AssertJSONCount("data.items", 22)
	owner.GetJSON("/admin/departments?per_page=-1").AssertOK().AssertJSONCount("data.items", 20)
	for _, n := range []string{"-1", "0"} {
		owner.GetJSON("/admin/login-logs?per_page="+n).AssertOK().AssertJSONCount("data.items", 20).AssertJSONPath("data.total", 22)
		owner.GetJSON("/admin/attachments?all=true&per_page="+n).AssertOK().AssertJSONPath("data.per_page", 20)
	}
	owner.GetJSON("/admin/login-logs?per_page=9999").AssertOK().AssertJSONPath("data.per_page", 500)
	owner.GetJSON("/admin/login-logs?page=2").AssertOK().AssertJSONCount("data.items", 2)
}

func TestRoleLevelAndPersonalHistory(t *testing.T) {
	guest := application(t)
	c := login(t, guest, "manager")
	id := add(t, c, "roles", payload{"name": "运营组长", "code": "ops", "level": 10, "scope": "all", "permissions": []string{"admin.users.store", "admin.roles.store", "admin.roles.update"}})
	add(t, c, "roles", payload{"name": "同级", "code": "peer", "level": 10})
	add(t, c, "roles", payload{"name": "成员", "code": "member", "level": 20})
	add(t, c, "users", payload{"username": "operator", "name": "操作员", "password": "fresh-test-password", "role_ids": []int64{id}})
	user := login(t, guest, "operator")
	user.GetJSON("/admin/me").AssertOK().AssertJSONPath("data.level", 10)
	user.GetJSON("/admin/users/options").AssertOK().AssertJSONPath("data.roles.0.name", "成员").AssertJSONMissingPath("data.roles.1")
	user.GetJSON("/admin/login-logs").AssertStatus(403)
	user.GetJSON("/admin/me/login-logs").AssertOK().AssertJSONPath("data.total", 1).AssertJSONPath("data.items.0.username", "operator")
	user.GetJSON("/admin/me/operation-logs").AssertOK().AssertJSONPath("data.total", 0)
	user.PostJSON("/admin/roles", payload{"name": "越级", "code": "invalid", "level": 10}).AssertStatus(403)
	user.PostJSON("/admin/roles", payload{"name": "越权", "code": "invalid", "level": 20, "permissions": []string{"admin.tasks.run"}}).AssertStatus(403)
	role := add(t, user, "roles", payload{"name": "下级", "code": "sub", "level": 20})
	user.PatchJSON(fmt.Sprintf("/admin/roles/%d", role), payload{"level": 9}).AssertStatus(403)
	user.GetJSON("/admin/me/operation-logs").AssertJSONPath("data.total", 1)
}

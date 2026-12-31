package admin_test

import (
	"fmt"
	"testing"

	"go.laravel.com/broadcast"
	"go.laravel.com/broadcasttest"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"github.com/dawnim/laravel-go-server/models"
)

func TestDefaultDirectoryAndPasswords(t *testing.T) {
	c := application(t)
	c.Seed("admin:defaults").AssertDatabaseCount("admin_roles", 1).AssertDatabaseCount("admin_departments", 1).AssertDatabaseCount("admin_positions", 1).AssertDatabaseCount("admin_users", 1)
	root := login(t, c, "manager")
	root.GetJSON("/admin/roles").AssertOK().AssertSee("测试").AssertSee("admin.users.password").AssertSee("admin.attachments.download").AssertSee("admin.cache.update").AssertSee("admin.queues.retry")
	root.GetJSON("/admin/positions").AssertOK().AssertSee("工程师")
	root.GetJSON("/admin/departments").AssertOK().AssertSee("技术部")
	root.GetJSON("/admin/menus?all=1").AssertOK().AssertSee("admin.users.status").AssertSee("admin.roles.permissions").AssertSee("admin.positions.import")
	root.GetJSON("/admin/menus").AssertOK().AssertDontSee("admin.users.status")
	root.PostJSON("/admin/users", payload{"username": "short", "name": "短密码", "password": "五个字而已"}).AssertStatus(422)
	id := add(t, root, "users", payload{"username": "six", "name": "六位密码", "password": "123456"})
	root.PatchJSON(fmt.Sprintf("/admin/users/%d", id), payload{"password": "12345"}).AssertStatus(422)
	key := c.PostJSON("/admin/login", payload{"username": "six", "password": "123456"}).AssertOK().JSON[struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}]().Data.Token
	me := c.WithToken(key)
	me.PutJSON("/admin/password", payload{"old_password": "123456", "password": "12345"}).AssertStatus(422)
	me.PutJSON("/admin/password", payload{"old_password": "123456", "password": "654321"}).AssertOK()
	c.PostJSON("/admin/login", payload{"username": "six", "password": "654321"}).AssertOK()
	role, err := model.Query[models.AdminRole]().WhereEq("code", "test").First(c.Context())
	if err != nil {
		t.Fatal(err)
	}
	root.PatchJSON(fmt.Sprintf("/admin/roles/%d", role.ID), payload{"name": "自定义角色", "permissions": []string{"admin.users.index"}}).AssertOK()
	c.Seed("admin:defaults")
	root.GetJSON("/admin/roles").AssertSee("自定义角色").AssertDontSee("admin.users.password")
}

func TestUserOptionsShowOnlyAssignedInactiveEntries(t *testing.T) {
	c := application(t)
	root := login(t, c, "manager")
	role := add(t, root, "roles", payload{"name": "旧角色", "code": "old_role"})
	position := add(t, root, "positions", payload{"name": "旧岗位", "code": "old_position"})
	id := add(t, root, "users", payload{"name": "旧账号", "username": "old_user", "password": "fresh-test-password", "role_ids": []int64{role}, "position_ids": []int64{position}})
	root.PatchJSON(fmt.Sprintf("/admin/roles/%d", role), payload{"status": 2}).AssertOK()
	root.PatchJSON(fmt.Sprintf("/admin/positions/%d", position), payload{"status": 2}).AssertOK()
	root.GetJSON("/admin/users/options").AssertOK().AssertDontSee("旧角色").AssertDontSee("旧岗位")
	path := fmt.Sprintf("/admin/users/options?user_id=%d", id)
	root.GetJSON(path).AssertOK().AssertJSONPath("data.roles.0.status", 2).AssertJSONPath("data.positions.0.status", 2).AssertSee("旧角色").AssertSee("旧岗位")
	manager := add(t, root, "roles", payload{"name": "受限", "code": "limited", "scope": "self", "permissions": []string{"admin.users.index", "admin.users.update"}})
	add(t, root, "users", payload{"name": "受限", "username": "limited", "password": "fresh-test-password", "role_ids": []int64{manager}})
	login(t, c, "limited").GetJSON(path).AssertStatus(404)
}

func TestEditingAccountDoesNotGrantSensitiveActions(t *testing.T) {
	c := application(t)
	root := login(t, c, "manager")
	role := add(t, root, "roles", payload{"name": "编辑员", "code": "editor", "level": 10, "scope": "all", "permissions": []string{"admin.users.index", "admin.users.update", "admin.roles.update"}})
	add(t, root, "users", payload{"username": "editor", "name": "编辑员", "password": "fresh-test-password", "role_ids": []int64{role}})
	id := add(t, root, "users", payload{"username": "staff", "name": "职员", "password": "fresh-test-password"})
	path := fmt.Sprintf("/admin/users/%d", id)
	staffRole := add(t, root, "roles", payload{"name": "职员", "code": "staff", "level": 100, "scope": "self"})
	user := login(t, c, "editor")
	user.PatchJSON(path, payload{"name": "新名称"}).AssertOK()
	user.DeleteJSON(path + "/cache").AssertStatus(403)
	for _, form := range []payload{{"status": 2}, {"password": "123456"}, {"role_ids": []int64{staffRole}}, {"home_path": "/system/users"}} {
		user.PatchJSON(path, form).AssertStatus(403)
	}
	user.PatchJSON(fmt.Sprintf("/admin/roles/%d", staffRole), payload{"scope": "all"}).AssertStatus(403)
	root.GetJSON(path).AssertJSONPath("data.status", 1).AssertJSONPath("data.home_path", "/dashboard")
}

func TestReloadGrantsDropsRevokedRoles(t *testing.T) {
	c := application(t)
	root := login(t, c, "manager")
	const key = "admin.users.status"
	role := add(t, root, "roles", payload{"name": "主管", "code": "lead", "scope": "all", "permissions": []string{key}})
	u := models.AdminUser{RoleIDs: db.NewJSON([]int64{role})}
	if err := u.LoadGrants(c.Context()); err != nil || !u.CanAll(key) {
		t.Fatal("initial grants", err)
	}
	u.RoleIDs.V = nil
	if err := u.LoadGrants(c.Context()); err != nil || u.Can(key) || u.CanAll(key) || len(u.Roles) != 0 {
		t.Fatal("revoked role is still active", err)
	}
}

func TestClearUserCache(t *testing.T) {
	c := application(t)
	root := login(t, c, "manager")
	root.GetJSON("/admin/menus?all=1").AssertOK().AssertSee("admin.users.cache")
	rootID := root.GetJSON("/admin/me").AssertOK().JSON[struct {
		Data models.AdminUser `json:"data"`
	}]().Data.ID
	dept := add(t, root, "departments", payload{"code": "ops", "name": "运营部"})
	child := add(t, root, "departments", payload{"code": "support", "name": "客服组", "parent_id": dept})
	view := add(t, root, "roles", payload{"code": "reader", "name": "查看员", "level": 10, "scope": "all", "permissions": []string{"admin.users.index"}})
	clear := add(t, root, "roles", payload{"code": "clear", "name": "清理员", "level": 10, "scope": "tree", "permissions": []string{"admin.users.cache"}})
	supervisor := add(t, root, "roles", payload{"code": "supervisor", "name": "主管", "level": 10})
	member := add(t, root, "roles", payload{"code": "member", "name": "成员", "level": 20, "permissions": []string{"admin.users.index"}})
	create := func(name string, department int64, roles ...int64) int64 {
		t.Helper()
		return add(t, root, "users", payload{"username": name, "name": name, "password": "fresh-test-password", "department_id": department, "role_ids": roles})
	}
	operator := create("operator", dept, view, clear)
	peer := create("peer", dept, supervisor)
	other := create("other", 0)
	staff := create("staff", child, member)
	user := login(t, c, "operator")
	target := login(t, c, "staff")
	sent := broadcasttest.New(c)
	path := func(id int64) string { return fmt.Sprintf("/admin/users/%d/cache", id) }

	c.DeleteJSON(path(staff)).AssertStatus(401)
	root.DeleteJSON(path(rootID)).AssertStatus(403)
	user.DeleteJSON(path(rootID)).AssertStatus(403)
	user.DeleteJSON(path(operator)).AssertStatus(403)
	user.DeleteJSON(path(peer)).AssertStatus(403)
	user.DeleteJSON(path(0)).AssertStatus(404)
	user.GetJSON(fmt.Sprintf("/admin/users/%d", other)).AssertOK()
	user.DeleteJSON(path(other)).AssertStatus(404)
	sent.AssertNothingBroadcasted()
	c.AssertDatabaseMissing("admin_operation_logs", db.Values{"resource": "users", "action": "cache"})

	user.DeleteJSON(path(staff)).AssertOK()
	events := sent.Named("user.cache-cleared")
	channel := broadcast.Presence(fmt.Sprintf("admin.%d", staff))
	if len(events) != 1 || len(events[0].Channels) != 1 || events[0].Channels[0] != channel || events[0].Payload()["id"] != float64(staff) {
		t.Fatalf("unexpected cache broadcast: %v", events)
	}
	target.GetJSON("/admin/me").AssertOK().AssertJSONPath("data.id", staff)
	c.AssertDatabaseHas("admin_operation_logs", db.Values{"resource": "users", "action": "cache", "resource_id": staff, "user_id": operator})
}

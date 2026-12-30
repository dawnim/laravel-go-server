package admin_test

import (
	"context"
	"fmt"
	"testing"

	"go.laravel.com/web"

	admin "github.com/dawnim/laravel-go-server"
	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/routes"
	"github.com/dawnim/laravel-go-server/services"
)

func TestFieldGrants(t *testing.T) {
	c := application(t, func(a *admin.Admin) {
		a.Menus = []models.AdminMenu{{
			Key: "bbs.users", Type: "page", Title: "社区用户", Sort: -1,
			Actions: []models.MenuAction{{Key: "update", Title: "修改资料"}},
			Fields: []models.FieldPermission{
				{Name: "email", Title: "邮箱", Read: true, Write: true, Filter: true, Sort: true},
				{Name: "phone", Title: "手机", Read: true, Export: true},
			},
		}}
	})
	root := login(t, c, "manager")
	root.GetJSON("/admin/menus").AssertOK().AssertDontSee("field_permissions")
	for _, endpoint := range []string{"/admin/menus?all=1", "/admin/permissions"} {
		root.GetJSON(endpoint).AssertOK().AssertJSONPath("data.0.key", "bbs.users").
			AssertJSONCount("data.0.children", 2).AssertJSONPath("data.0.children.1.key", "bbs.users.update").
			AssertJSONCount("data.0.field_permissions", 2).
			AssertJSONPath("data.0.field_permissions.0", payload{"name": "email", "title": "邮箱", "actions": payload{
				"read": "bbs.users.email.read", "write": "bbs.users.email.write", "filter": "bbs.users.email.filter", "sort": "bbs.users.email.sort",
			}}).
			AssertJSONPath("data.0.field_permissions.1.actions.export", "bbs.users.phone.export").
			AssertJSONMissingPath("data.1.field_permissions")
	}
	root.GetJSON("/admin/roles").AssertOK().AssertSee("bbs.users.email.filter").AssertSee("bbs.users.phone.export")
	c.Command("admin:snapshot").AssertSuccessful().AssertOutputContains("bbs.users.email.read").AssertOutputContains("bbs.users.phone.export")

	// 只有全站范围的权限可以授予。没有查看权时，排序不能单独授权，修改可以。
	grants := []string{"admin.roles.index", "admin.roles.store", "admin.roles.permissions", "admin.users.store", "admin.users.roles", "bbs.users.email.write", "bbs.users.email.sort"}
	role := add(t, root, "roles", payload{"name": "主管", "code": "lead", "level": 10, "scope": "all", "permissions": grants})
	limited := add(t, root, "roles", payload{"name": "本人", "code": "self", "scope": "self", "permissions": []string{"bbs.users.email.read"}})
	add(t, root, "users", payload{"username": "lead", "name": "主管", "password": "fresh-test-password", "role_ids": []int64{role, limited}})
	lead := login(t, c, "lead")
	lead.GetJSON("/admin/permissions").AssertOK().AssertJSONPath("data.0.key", "bbs.users").
		AssertJSONMissingPath("data.0.children").AssertJSONCount("data.0.field_permissions", 1).
		AssertJSONPath("data.0.field_permissions.0.actions", payload{"write": "bbs.users.email.write"})
	for _, key := range []string{"bbs.users.email.read", "bbs.users.email.sort"} {
		lead.PostJSON("/admin/roles", payload{"name": "越权", "code": "invalid", "permissions": []string{key}}).AssertStatus(403)
	}
	// 已有角色也不能绕过字段授权范围。
	sortOnly := add(t, root, "roles", payload{"name": "仅排序", "code": "sort_only", "permissions": []string{"bbs.users.email.sort"}})
	lead.GetJSON("/admin/roles?keyword=sort_only").AssertOK().AssertJSONPath("data.items.0.read_only", true)
	lead.GetJSON("/admin/users/options").AssertOK().AssertDontSee("仅排序")
	lead.PostJSON("/admin/users", payload{"username": "clerk", "name": "组员", "password": "fresh-test-password", "role_ids": []int64{sortOnly}}).AssertStatus(403)
	add(t, lead, "roles", payload{"name": "编辑", "code": "edit", "permissions": []string{"bbs.users.email.write"}})
}

func TestFieldPolicy(t *testing.T) {
	row := payload{"id": 1, "name": "青屿", "email": "a@example.org"}
	item := func(*web.Request) *web.Response { return handlers.OK(row) }
	sheet := services.TransferResource{Name: "members", Allow: services.AllowTransfer("app.members"), Keys: []string{"email"},
		Count: func(context.Context, models.TransferFilters) (int, error) {
			t.Fatal("unauthorized export reached Count")
			return 0, nil
		},
	}
	c := application(t, func(a *admin.Admin) {
		a.Resources = []routes.Resource{{
			Name: "members", Title: "成员", Transfer: &sheet, Fields: []models.FieldPermission{{Name: "email", Title: "邮箱", Read: true, Write: true, Filter: true, Sort: true, Export: true}},
			Index: func(*web.Request) *web.Response { return handlers.OK(payload{"items": []payload{row}}) },
			Show:  item, Store: item, Update: item, Destroy: item,
		}}
	})
	root := login(t, c, "manager")
	perms := []string{"app.members.index", "app.members.store", "app.members.update", "app.members.export", "app.members.import", "app.members.email.sort"}
	role := add(t, root, "roles", payload{"code": "members", "name": "成员", "scope": "all", "permissions": perms})
	add(t, root, "users", payload{"username": "desk", "name": "编辑", "password": "fresh-test-password", "role_ids": []int64{role}})
	user := login(t, c, "desk")
	const path = "/admin/members"
	user.GetJSON(path).AssertOK().AssertJSONMissingPath("data.items.0.email").AssertJSONPath("data.items.0.name", "青屿")
	user.GetJSON(path + "/1").AssertOK().AssertJSONMissingPath("data.email")
	user.GetJSON(path + "?keyword=a").AssertStatus(403)
	user.GetJSON(path + "?sort_by=email").AssertStatus(403)
	user.PatchJSON(path+"/1", payload{"name": "新昵称"}).AssertOK().AssertJSONMissingPath("data.email")
	user.PatchJSON(path+"/1", payload{"email": nil}).AssertStatus(403)
	user.PatchJSON(path+"/1", payload{"Email": "other@example.org"}).AssertStatus(403)
	user.PostJSON(path, row).AssertStatus(403)
	user.PutJSON(path+"/1", payload{"name": "新昵称"}).AssertStatus(403)
	user.PostJSON(path+"/exports", payload{}).AssertStatus(403)
	user.GetJSON(path + "/import-template").AssertStatus(403)
	perms = append(perms, "app.members.email.read", "app.members.email.write", "app.members.email.export")
	root.PatchJSON(fmt.Sprintf("/admin/roles/%d", role), payload{"permissions": perms}).AssertOK()
	user = login(t, c, "desk")
	user.GetJSON(path+"?sort_by=email").AssertOK().AssertJSONPath("data.items.0.email", row["email"])
	user.PostJSON(path+"/exports", payload{"keyword": "secret"}).AssertStatus(403)
	user.PostJSON(path, row).AssertOK()
	user.GetJSON("/admin/api-docs").AssertStatus(404)
	root.PatchJSON(fmt.Sprintf("/admin/roles/%d", role), payload{"permissions": []string{"app.members.index", "app.members.update"}}).AssertOK()
	user.GetJSON(path).AssertOK().AssertJSONMissingPath("data.items.0.email")
	user.GetJSON(path + "?sort_by=email").AssertStatus(403)
	user.PatchJSON(path+"/1", payload{"email": "new@example.org"}).AssertStatus(403)
}

func TestAdminContracts(t *testing.T) {
	c := application(t)
	c.Command("admin:check").AssertSuccessful()
	c.Command("admin:inspect --permission=admin.users.store").AssertSuccessful().AssertOutputContains("POST /admin/users")
	c.Command("admin:inspect --table=admin_users").AssertSuccessful().AssertOutputContains("GET /admin/users").AssertOutputContains("routes/resource.go:")
	c.Command("admin:inspect --permission=admin.positions.export").AssertSuccessful().AssertOutputContains("POST /admin/positions/exports")
	c.Command("admin:types").AssertSuccessful().AssertOutputContains("AdminAPI").AssertOutputContains("PATCH /admin/users/{id}")
	c.Command("admin:openapi").AssertSuccessful().AssertOutputContains("3.1.0")
	file := t.TempDir() + "/baseline.json"
	c.Command("admin:snapshot --output=" + file).AssertSuccessful()
	c.Command("admin:check --from=" + file).AssertSuccessful()
}

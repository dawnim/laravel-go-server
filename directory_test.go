package admin_test

import (
	"fmt"
	"testing"
)

func TestAdminProfileAndDepartmentOptions(t *testing.T) {
	client := application(t)
	admin := login(t, client, "manager")
	ops := add(t, admin, "departments", payload{"name": "运营部", "code": "ops"})
	it := add(t, admin, "departments", payload{"name": "技术部", "code": "it"})
	manager := add(t, admin, "roles", payload{"name": "经理", "code": "operator", "level": 10, "scope": "department", "permissions": []string{"admin.users.index", "admin.users.store", "admin.roles.index"}})
	owner := add(t, admin, "users", payload{
		"name": "部门经理", "username": "operator", "department_id": ops, "role_ids": []int64{manager},
		"password": "fresh-test-password", "home_path": "/system/users", "gender": 2, "remark": "试用",
	})
	user := login(t, client, "operator")
	user.GetJSON("/admin/me").AssertOK().AssertJSONPath("data.home_path", "/system/users")
	user.GetJSON("/admin/departments").AssertStatus(403)
	user.GetJSON("/admin/permissions").AssertOK().AssertJSONMissingPath("data.0")
	user.GetJSON("/admin/roles").AssertOK().AssertJSONPath("data.items.0.read_only", true)
	user.GetJSON("/admin/users").AssertOK().AssertJSONPath("data.items.0.read_only", true)
	user.GetJSON("/admin/users/options").AssertOK().AssertJSONPath("data.unassigned", false).
		AssertJSONPath("data.departments.0.id", ops).AssertJSONMissingPath("data.departments.1")
	user.GetJSON("/admin/users/options?action=update").AssertStatus(403)
	user.PostJSON("/admin/users", payload{"name": "越权", "username": "second", "password": "fresh-test-password", "department_id": it}).AssertStatus(403)
	path := fmt.Sprintf("/admin/users/%d", owner)
	admin.PatchJSON(path, payload{"home_path": "https://example.com"}).AssertStatus(422)
	admin.PatchJSON(path, payload{"home_path": "/system/positions"}).AssertStatus(422)
	admin.PatchJSON(path, payload{"name": "运营经理"}).AssertOK().AssertJSONPath("data.gender", 2).AssertJSONPath("data.remark", "试用").AssertJSONPath("data.home_path", "/system/users")
}

func TestRoleSortingAndScope(t *testing.T) {
	c := login(t, application(t), "manager")
	add(t, c, "roles", payload{"name": "低", "code": "low", "level": 500})
	add(t, c, "roles", payload{"name": "高", "code": "high", "level": 10})
	c.GetJSON("/admin/roles?sort_by=level&sort_order=desc&per_page=1").AssertOK().AssertJSONPath("data.items.0.code", "low")
	c.GetJSON("/admin/roles?sort_by=level&sort_order=asc&per_page=1").AssertOK().AssertJSONPath("data.items.0.code", "high")
	c.GetJSON("/admin/roles?sort_by=invalid_column&sort_order=asc").AssertOK()
	c.PostJSON("/admin/roles", payload{"name": "空范围", "code": "empty", "scope": "custom"}).AssertStatus(422)
}

func TestCustomMenuParentsAndFrames(t *testing.T) {
	c := login(t, application(t), "manager")
	menu := payload{"key": "outside", "title": "嵌入页", "type": "link", "is_iframe": true, "path": "https://example.com", "status": 1}
	add(t, c, "menus", menu)
	c.PostJSON("/admin/menus", payload{"key": "badframe", "title": "异常地址", "type": "link", "is_iframe": true, "path": "data:text/plain,hi", "status": 1}).AssertStatus(422)
	c.PostJSON("/admin/menus", payload{"key": "badchild", "title": "外链下级", "type": "page", "path": "/view", "status": 1, "parent_key": "custom.outside"}).AssertStatus(422)
	c.PostJSON("/admin/menus", payload{"key": "duplicate", "title": "重复路由", "type": "page", "path": "/system/users", "status": 1}).AssertStatus(422)
	id := add(t, c, "menus", payload{"key": "reports", "title": "报表", "type": "page", "path": "/reports", "status": 1})
	c.PostJSON("/admin/menus", payload{"key": "reports.index", "title": "重复权限", "type": "button", "status": 1}).AssertStatus(422)
	role := add(t, c, "roles", payload{"name": "报表", "code": "reports", "permissions": []string{"custom.reports.index"}})
	c.DeleteJSON(fmt.Sprintf("/admin/menus/%d", id)).AssertStatus(409)
	c.DeleteJSON(fmt.Sprintf("/admin/roles/%d", role)).AssertOK()
	child := add(t, c, "menus", payload{"key": "reports.print", "title": "打印", "type": "button", "parent_key": "custom.reports", "status": 1})
	c.DeleteJSON(fmt.Sprintf("/admin/menus/%d", id)).AssertStatus(409)
	c.DeleteJSON(fmt.Sprintf("/admin/menus?ids=%d,%d", child, id)).AssertOK()
}

func TestDirectoryFilters(t *testing.T) {
	c := login(t, application(t), "manager")
	for _, resource := range []string{"positions", "departments", "roles"} {
		add(t, c, resource, payload{"name": "East Sales", "code": "sales-east"})
		add(t, c, resource, payload{"name": "West Sales", "code": "sales-west"})
		add(t, c, resource, payload{"name": "East Support", "code": "support-east"})
		c.GetJSON("/admin/"+resource+"?name=Sales&code=east").AssertOK().AssertJSONPath("data.total", 1).AssertJSONPath("data.items.0.code", "sales-east")
	}
	c.PostJSON("/admin/positions/exports", payload{"name": "Sales", "code": "east", "format": "csv"}).AssertOK().AssertSee("sales-east").AssertDontSee("sales-west").AssertDontSee("support-east")
	add(t, c, "users", payload{"username": "sales", "name": "Sales", "phone": "13900005678", "password": "fresh-test-password"})
	c.GetJSON("/admin/users?username=sale&phone=5678").AssertOK().AssertJSONPath("data.total", 1).AssertJSONPath("data.items.0.username", "sales")
	c.GetJSON("/admin/users?username=manager&phone=5678").AssertOK().AssertJSONPath("data.total", 0)
}

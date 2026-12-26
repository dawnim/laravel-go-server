package permissions

import (
	"testing"

	"go.laravel.com/db"

	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func TestAssignableKeepsMenuHierarchyAndOnlyGrantableActions(t *testing.T) {
	menus := append(services.SystemMenus(), models.AdminMenu{
		Type: "button", Key: "custom.print", ParentKey: "admin.users", Title: "打印",
	})
	me := &models.AdminUser{Grants: []models.AdminRole{
		{Scope: "all", Permissions: db.NewJSON([]string{"admin.users.index", "custom.print"})},
		{Scope: "self", Permissions: db.NewJSON([]string{"admin.roles.update"})},
	}}
	tree := assignable(services.MenuTree(menus, me, true), me)
	if len(tree) != 1 || tree[0].Key != "admin.system" || tree[0].Type != "directory" {
		t.Fatalf("unexpected directories: %+v", tree)
	}
	pages := tree[0].Children
	if len(pages) != 1 || pages[0].Key != "admin.users" || pages[0].Type != "page" {
		t.Fatalf("unexpected pages: %+v", pages)
	}
	actions := pages[0].Children
	if len(actions) != 2 || actions[0].Key != "custom.print" || actions[1].Key != "admin.users.index" {
		t.Fatalf("unexpected actions: %+v", actions)
	}
}

func TestLinksAreAuthorizedDirectly(t *testing.T) {
	const access = "custom.docs.index"
	me := &models.AdminUser{
		Permissions: []string{access},
		Grants:      []models.AdminRole{{Scope: "all", Permissions: db.NewJSON([]string{access})}},
	}
	for _, link := range []models.AdminMenu{
		{Key: "custom.docs", Type: "link", Status: 1},
		{Key: "custom.docs", Type: "link", Status: 1, IsIframe: true},
		{Key: "custom.docs", Type: "iframe", Status: 1},
	} {
		items := []models.AdminMenu{link, {Key: "app.other", Type: "link", Status: 1}}
		rows := services.MenuTree(items, me, true)
		if len(rows) != 2 || len(rows[0].Children) != 0 || len(rows[1].Children) != 0 {
			t.Fatalf("外链不应生成操作按钮: %+v", rows)
		}
		tree := assignable(rows, me)
		if len(tree) != 1 || tree[0].Type != "link" || tree[0].Key != access || len(tree[0].Children) != 0 {
			t.Fatalf("只允许直接授予已有的外链访问权限: %+v", tree)
		}
		if nav := services.MenuTree(items, me, false); len(nav) != 1 || nav[0].Key != link.Key {
			t.Fatalf("外链可见范围发生变化: %+v", nav)
		}
	}
}

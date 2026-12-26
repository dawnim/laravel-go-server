package admin_test

import (
	"fmt"
	"testing"

	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func TestMenuDisplayOptions(t *testing.T) {
	client := application(t)
	admin := login(t, client, "manager")
	form := payload{"key": "report", "title": "报表", "path": "/report", "type": "page", "status": 1}
	id := add(t, admin, "menus", form)
	path := fmt.Sprintf("/admin/menus/%d", id)
	admin.GetJSON(path).AssertOK().AssertJSONPath("data.is_hidden", false).
		AssertJSONPath("data.is_fixed_tab", false).AssertJSONPath("data.is_keep_alive", true).AssertJSONPath("data.is_full_page", false)
	form["is_keep_alive"] = false
	admin.PutJSON(path, form).AssertOK().AssertJSONPath("data.is_keep_alive", false)
	delete(form, "is_keep_alive")
	admin.PutJSON(path, form).AssertOK().AssertJSONPath("data.is_keep_alive", false)
	for _, key := range []string{"is_hidden", "is_fixed_tab", "is_keep_alive", "is_full_page"} {
		form[key] = true
	}
	admin.PutJSON(path, form).AssertOK()

	role := add(t, admin, "roles", payload{"name": "报表", "code": "report", "permissions": []string{"custom.report.index"}})
	add(t, admin, "users", payload{"username": "reader", "name": "查看", "password": "fresh-test-password", "role_ids": []int64{role}})
	reader := login(t, client, "reader")
	reader.GetJSON("/admin/menus").AssertOK().AssertJSONPath("data.0.key", "admin.overview").AssertJSONPath("data.0.type", "directory").
		AssertJSONPath("data.0.children.0.key", "admin.dashboard").AssertJSONPath("data.0.children.0.path", "/dashboard").
		AssertJSONPath("data.0.children.0.is_keep_alive", true).
		AssertJSONPath("data.1.key", "custom.report").AssertJSONPath("data.1.is_hidden", true).
		AssertJSONPath("data.1.is_fixed_tab", true).AssertJSONPath("data.1.is_keep_alive", true).AssertJSONPath("data.1.is_full_page", true)
	add(t, admin, "users", payload{"username": "guest", "name": "访客", "password": "fresh-test-password"})
	login(t, client, "guest").GetJSON("/admin/menus").AssertOK().AssertDontSee("custom.report")

	form["type"], form["path"] = "link", "https://example.com"
	admin.PutJSON(path, form).AssertOK()
	admin.GetJSON(path).AssertOK().AssertJSONPath("data.is_hidden", true).
		AssertJSONPath("data.is_fixed_tab", false).AssertJSONPath("data.is_keep_alive", false).AssertJSONPath("data.is_full_page", false)
	form["is_iframe"] = true
	delete(form, "is_keep_alive")
	admin.PutJSON(path, form).AssertOK().AssertJSONPath("data.type", "link").
		AssertJSONPath("data.is_iframe", true).AssertJSONPath("data.is_keep_alive", true)
	reader.GetJSON("/admin/menus").AssertOK().AssertJSONPath("data.1.key", "custom.report").
		AssertJSONPath("data.1.type", "link").AssertJSONPath("data.1.is_iframe", true)
	reader.PutJSON(path, form).AssertStatus(403)
	admin.DeleteJSON(path).AssertStatus(409)

	// 仅切换状态，不改外链的打开方式或缓存选项。
	delete(form, "is_iframe")
	form["status"], form["is_keep_alive"] = 2, false
	admin.PutJSON(path, form).AssertOK().AssertJSONPath("data.is_iframe", true)
	reader.GetJSON("/admin/menus").AssertOK().AssertDontSee("custom.report")
	form["status"] = 1
	delete(form, "is_keep_alive")
	admin.PutJSON(path, form).AssertOK()
	reader.GetJSON("/admin/menus").AssertOK().AssertJSONPath("data.1.is_iframe", true).
		AssertJSONPath("data.1.is_keep_alive", false)

	form["is_iframe"] = false
	admin.PutJSON(path, form).AssertOK().AssertJSONPath("data.is_iframe", false).
		AssertJSONPath("data.is_fixed_tab", false).AssertJSONPath("data.is_full_page", false)
	form["type"], form["path"], form["is_iframe"] = "page", "/report", true
	admin.PutJSON(path, form).AssertOK().AssertJSONPath("data.is_iframe", false)
}

func TestMenuLinkValidationAndLegacyInput(t *testing.T) {
	admin := login(t, application(t), "manager")
	form := payload{"key": "link", "title": "外链", "type": "link", "status": 1}
	for _, iframe := range []bool{false, true} {
		form["is_iframe"] = iframe
		for _, path := range []string{"/report", "data:text/plain,hi", "https://:443"} {
			form["path"] = path
			admin.PostJSON("/admin/menus", form).AssertStatus(422)
		}
	}
	form["type"], form["path"] = "iframe", "https://example.com"
	delete(form, "is_iframe")
	admin.PostJSON("/admin/menus", form).AssertOK().AssertJSONPath("data.type", "link").
		AssertJSONPath("data.is_iframe", true).AssertJSONPath("data.is_keep_alive", true)
}

func TestCodeMenuLinks(t *testing.T) {
	menus := services.MenuTree([]models.AdminMenu{
		{Key: "old", Type: "iframe"},
		{Key: "new", Type: "link", IsIframe: true},
		{Key: "external", Type: "link"},
	}, nil, true)
	for _, menu := range menus {
		embedded := menu.Key != "external"
		if menu.Type != "link" || menu.IsIframe != embedded || *menu.IsKeepAlive != embedded {
			t.Fatalf("外链打开方式或默认缓存错误: %+v", menu)
		}
	}
}

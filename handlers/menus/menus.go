package menus

import (
	"context"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func Index(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	all := r.URL.Query().Get("all") == "1"
	if all && !user.Can("admin.menus.index") {
		return web.Abort(403)
	}
	items, err := services.Menus(r)
	if err != nil {
		return web.Fail(err)
	}
	return handlers.OK(services.MenuTree(items, user, all))
}

type Input struct {
	Key         string `json:"key"`
	Title       string `json:"title"`
	Icon        string `json:"icon"`
	Status      int    `json:"status"`
	Path        string `json:"path"`
	Sort        int    `json:"sort"`
	ParentKey   string `json:"parent_key"`
	Type        string `json:"type"`
	IsIframe    *bool  `json:"is_iframe"`
	IsHidden    bool   `json:"is_hidden"`
	IsFixedTab  bool   `json:"is_fixed_tab"`
	IsKeepAlive *bool  `json:"is_keep_alive"`
	IsFullPage  bool   `json:"is_full_page"`
}

var validKey = regexp.MustCompile("^custom[.][a-zA-Z0-9_.-]+$")

func Store(r *web.Request) *web.Response { return save(r, 0) }

func Update(r *web.Request) *web.Response {
	id, err := handlers.ID(r)
	if err != nil {
		return web.Fail(err)
	}
	return save(r, id)
}

func save(r *web.Request, id int64) *web.Response {
	f, err := r.Bind[Input]()
	if err != nil {
		return web.Fail(err)
	}
	if !strings.HasPrefix(f.Key, "custom.") {
		f.Key = "custom." + f.Key
	}
	if !validKey.MatchString(f.Key) || f.Title == "" || !slices.Contains([]string{"directory", "page", "button", "link", "iframe"}, f.Type) || f.Status < 1 || f.Status > 2 {
		return handlers.Error(422, "请检查菜单标识、标题、类型和状态")
	}
	if f.Type == "link" || f.Type == "iframe" {
		u, err := url.Parse(f.Path)
		if err != nil || u.Hostname() == "" || u.Scheme != "https" && u.Scheme != "http" {
			return handlers.Error(422, "请输入有效的网页地址")
		}
	} else if f.Type == "button" {
		f.Path, f.Icon = "", ""
	} else if !strings.HasPrefix(f.Path, "/") || strings.HasPrefix(f.Path, "//") || strings.Contains(f.Path, "\\") {
		return handlers.Error(422, "页面路径必须以单个 / 开头")
	}
	var item models.AdminMenu
	err = services.ChangeDirectory(r, func(ctx context.Context) error {
		items, err := services.Menus(ctx)
		if err != nil {
			return err
		}
		parents := map[string]models.AdminMenu{}
		for _, m := range items {
			if (m.Key == f.Key || models.MenuPermission(m.Key, m.Type) == f.Key || models.MenuPermission(f.Key, f.Type) == m.Key) && (id == 0 || m.ID != id) {
				return web.Errorf(422, "菜单标识已存在")
			}
			if m.Key != f.Key && (f.Type == "page" || f.Type == "directory") && m.Path == f.Path {
				return web.Errorf(422, "路由路径已存在")
			}
			if m.ParentKey == f.Key && !canContain(f.Type, m.Type) {
				return web.Errorf(422, "请先调整下级菜单")
			}
			parents[m.Key] = m
		}
		if f.ParentKey != "" {
			parent := parents[f.ParentKey]
			if !canContain(parent.Type, f.Type) {
				return web.Errorf(422, "上级菜单无效")
			}
		}
		for key := f.ParentKey; key != ""; key = parents[key].ParentKey {
			_, ok := parents[key]
			if !ok || key == f.Key {
				return web.Errorf(422, "上级菜单无效")
			}
		}
		var before any
		action := "store"
		if id != 0 {
			item, err = model.Find[models.AdminMenu](ctx, id)
			if err != nil {
				return err
			}
			if item.Key != f.Key {
				return web.Errorf(422, "菜单标识创建后不能修改")
			}
			if models.MenuPermission(item.Key, item.Type) != models.MenuPermission(f.Key, f.Type) {
				if err := checkGrants(ctx, item); err != nil {
					return err
				}
			}
			before = item
			if f.IsKeepAlive == nil && item.IsPage() {
				f.IsKeepAlive = item.IsKeepAlive
			}
			action = "update"
		}
		item.Key, item.Title, item.ParentKey, item.Type, item.Path, item.Icon, item.Status, item.Sort = f.Key, f.Title, f.ParentKey, f.Type, f.Path, f.Icon, f.Status, f.Sort
		if f.IsIframe != nil {
			item.IsIframe = *f.IsIframe
		}
		item.IsHidden, item.IsFixedTab = f.IsHidden, f.IsFixedTab
		item.IsKeepAlive, item.IsFullPage = f.IsKeepAlive, f.IsFullPage
		item.NormalizeDisplay()
		if id == 0 {
			err = model.Create(ctx, &item)
		} else {
			err = model.Save(ctx, &item)
		}
		if err != nil {
			return err
		}
		return services.Audit(ctx, r, "menus", action, item.ID, before, item)
	})
	item.Source = "custom"
	return handlers.Result(item, err)
}

func canContain(parent, child string) bool {
	return parent == "directory" || parent == "page" && child == "button"
}

func checkGrants(ctx context.Context, m models.AdminMenu) error {
	key := models.MenuPermission(m.Key, m.Type)
	if key == "" {
		return nil
	}
	return handlers.InUse(model.Query[models.AdminRole]().WhereJSONContains("permissions", key).Exists(ctx))
}

func Destroy(r *web.Request) *web.Response {
	return handlers.Destroy(r, "menus", func(ctx context.Context, m models.AdminMenu) error {
		child, err := model.Query[models.AdminMenu]().WhereEq("parent_key", m.Key).Exists(ctx)
		if err != nil {
			return err
		}
		if child {
			return web.Errorf(409, "该菜单还有下级菜单")
		}
		return checkGrants(ctx, m)
	})
}

func Show(r *web.Request) *web.Response { return handlers.Show[models.AdminMenu](r) }

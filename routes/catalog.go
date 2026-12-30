package routes

import (
	"cmp"
	"fmt"
	"path"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
)

// Catalog reads the application's real route table after all packages have booted.
type Catalog struct {
	router    *routing.Router
	bindings  map[string]Endpoint
	menus     map[string]models.AdminMenu
	Resources map[string]Resource
	// Categories maps route prefixes to a module path within the admin or client API.
	Categories map[string][]string
}

func (d *Catalog) Record(route *routing.Route, permissions ...string) *routing.Route {
	if d.bindings == nil {
		d.bindings = map[string]Endpoint{}
	}
	_, file, line, _ := runtime.Caller(2)
	source := fmt.Sprintf("%s/%s:%d", filepath.Base(filepath.Dir(file)), filepath.Base(file), line)
	d.bindings[route.String()] = Endpoint{Source: source, Permissions: permissions}
	return route
}

type Endpoint struct {
	Category    []string          `json:"category"`
	Source      string            `json:"source,omitempty"`
	Method      string            `json:"method"`
	Path        string            `json:"path"`
	Name        string            `json:"name,omitempty"`
	Handler     string            `json:"handler"`
	Middleware  []string          `json:"middleware,omitempty"`
	Permissions []string          `json:"permissions,omitempty"`
	Model       string            `json:"model,omitempty"`
	Table       string            `json:"table,omitempty"`
	Input       map[string]string `json:"input,omitempty"`
	Output      map[string]string `json:"output,omitempty"`
	List        bool              `json:"list,omitempty"`
}

func (d *Catalog) Endpoints() []Endpoint {
	var out []Endpoint
	for _, route := range d.router.Routes() {
		if !strings.HasPrefix(route.URI, "/admin/") && !strings.HasPrefix(route.URI, "/api/") {
			continue
		}
		if route.URI == "/admin/" || strings.HasSuffix(route.URI, "/{fallback...}") {
			continue
		}
		for _, method := range route.Methods {
			if method == "HEAD" {
				continue
			}
			e := d.bindings[method+" "+route.Domain+route.URI]
			e.Method, e.Path, e.Name = method, route.URI, route.Name
			e.Handler, e.Middleware = route.Handler, route.Middleware
			e.Category = d.category(e)
			path := strings.TrimSuffix(e.Path, "/{id}")
			if res, ok := d.Resources[path]; ok && res.Model != nil {
				t := reflect.TypeOf(res.Model)
				e.Model = t.String()
				e.Table = db.TableName(t.Name())
				if named, ok := reflect.New(t).Interface().(interface{ TableName() string }); ok {
					e.Table = named.TableName()
				}
				if method != "DELETE" && !(res.NoUpdateBody && (method == "PATCH" || method == "PUT")) {
					e.Output = fields(t)
				}
				e.List = method == "GET" && path == e.Path
				if method == "POST" || method == "PATCH" || method == "PUT" {
					e.Input = fields(reflect.TypeOf(res.Input))
				}
			}
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(a, b Endpoint) int {
		return cmp.Or(strings.Compare(a.Path, b.Path), strings.Compare(a.Method, b.Method))
	})
	return out
}

func (d *Catalog) category(e Endpoint) []string {
	side, rest, _ := strings.Cut(e.Path[1:], "/")
	resource, _, _ := strings.Cut(rest, "/")
	root := "后台管理"
	if side == "api" {
		root = "前台应用"
	}
	for prefix := e.Path; prefix != "/"; prefix = path.Dir(prefix) {
		if names := d.Categories[prefix]; len(names) > 0 {
			return append([]string{root}, names...)
		}
	}
	if side == "admin" {
		key := "admin." + resource
		if len(e.Permissions) > 0 {
			key, _, _ = strings.CutLast(e.Permissions[0], ".")
		}
		if menu, ok := d.menus[key]; ok {
			if parent := d.menus[menu.ParentKey]; parent.Title != "" {
				return []string{root, parent.Title, menu.Title}
			}
			return []string{root, menu.Title}
		}
	}
	switch resource {
	case "login", "logout", "captcha", "register":
		return []string{root, "账号认证", "登录注册"}
	case "me", "profile", "password", "devices":
		return []string{root, "账号认证", "个人中心"}
	case "site", "version":
		return []string{root, "通用服务", "站点信息"}
	case "attachment-categories", "attachment-disks", "attachments":
		return []string{root, "通用服务", "附件管理"}
	case "broadcasting":
		return []string{root, "消息中心", "频道授权"}
	case "notifications", "unread":
		return []string{root, "消息中心", "站内通知"}
	case "conversations", "messages":
		return []string{root, "消息中心", "即时聊天"}
	case "transfers":
		return []string{root, "任务结果", "导入导出"}
	}
	return []string{root, resource}
}

func fields(t reflect.Type) map[string]string {
	if t == nil {
		return nil
	}
	fields := map[string]string{}
	for _, f := range reflect.VisibleFields(t) {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if f.IsExported() && name != "" && name != "-" {
			fields[name] = fieldType(f.Type)
		}
	}
	return fields
}

func fieldType(t reflect.Type) string {
	if t.Kind() == reflect.Pointer {
		return fieldType(t.Elem()) + " | null"
	}
	if t.PkgPath() == "go.laravel.com/validation" && strings.HasPrefix(t.Name(), "Sometimes[") || t.PkgPath() == "go.laravel.com/db" && strings.HasPrefix(t.Name(), "JSON[") {
		return fieldType(t.Field(0).Type)
	}
	switch t.Kind() {
	case reflect.Slice, reflect.Array:
		return "Array<" + fieldType(t.Elem()) + ">"
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Float32, reflect.Float64:
		return "number"
	}
	return "unknown"
}

func (d *Catalog) Show(r *web.Request) *web.Response {
	endpoints := d.Endpoints()
	query := r.URL.Query()
	if query.Get("format") == "openapi" {
		if category := query["category"]; len(category) > 0 {
			endpoints = slices.DeleteFunc(endpoints, func(e Endpoint) bool {
				return len(e.Category) < len(category) || !slices.Equal(e.Category[:len(category)], category)
			})
		}
		return web.JSON(OpenAPI(endpoints))
	}
	return handlers.OK(endpoints)
}

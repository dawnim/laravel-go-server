package routes

import (
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/middleware"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers/attachments"
	"github.com/dawnim/laravel-go-server/handlers/caches"
	"github.com/dawnim/laravel-go-server/handlers/captcha"
	"github.com/dawnim/laravel-go-server/handlers/dashboard"
	"github.com/dawnim/laravel-go-server/handlers/databases"
	"github.com/dawnim/laravel-go-server/handlers/departments"
	"github.com/dawnim/laravel-go-server/handlers/devices"
	"github.com/dawnim/laravel-go-server/handlers/files"
	"github.com/dawnim/laravel-go-server/handlers/generator"
	"github.com/dawnim/laravel-go-server/handlers/loginlogs"
	"github.com/dawnim/laravel-go-server/handlers/maillogs"
	"github.com/dawnim/laravel-go-server/handlers/menus"
	"github.com/dawnim/laravel-go-server/handlers/monitor"
	"github.com/dawnim/laravel-go-server/handlers/operationlogs"
	"github.com/dawnim/laravel-go-server/handlers/password"
	"github.com/dawnim/laravel-go-server/handlers/permissions"
	"github.com/dawnim/laravel-go-server/handlers/positions"
	"github.com/dawnim/laravel-go-server/handlers/profile"
	"github.com/dawnim/laravel-go-server/handlers/queuebatches"
	"github.com/dawnim/laravel-go-server/handlers/queuefailures"
	"github.com/dawnim/laravel-go-server/handlers/queuemetrics"
	"github.com/dawnim/laravel-go-server/handlers/queues"
	"github.com/dawnim/laravel-go-server/handlers/queueworkers"
	"github.com/dawnim/laravel-go-server/handlers/roles"
	"github.com/dawnim/laravel-go-server/handlers/sessions"
	"github.com/dawnim/laravel-go-server/handlers/settings"
	"github.com/dawnim/laravel-go-server/handlers/site"
	"github.com/dawnim/laravel-go-server/handlers/slowjobs"
	"github.com/dawnim/laravel-go-server/handlers/testmail"
	"github.com/dawnim/laravel-go-server/handlers/users"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func (d *Catalog) Admin(resources []Resource, menus ...models.AdminMenu) func(*routing.Router, *config.Config) {
	return func(route *routing.Router, cfg *config.Config) {
		d.router = route
		d.menus = map[string]models.AdminMenu{}
		for _, menu := range append(services.SystemMenus(), menus...) {
			d.menus[menu.Key] = menu
		}
		if d.Resources == nil {
			d.Resources = map[string]Resource{}
		}
		route.Get("/media/{name}", attachments.Public)
		admin := route.Prefix("/admin").Middleware(web.MiddlewareFunc(jsonRequest))
		admin.Get("/site", site.Show)
		admin.Get("/site/logo", site.Logo)
		admin.Get("/captcha", captcha.Show).Middleware(middleware.ThrottlePerMinute(60))
		admin.Post("/login", sessions.Store).Middleware(middleware.ThrottlePerMinute(30))
		admin.Middleware(auth.Via(services.Authenticate)).Group(func(r *routing.Router) {
			d.authenticated(r)
			if cfg.App.Env == config.Local {
				d.require(r.Get("/api-docs", d.Show), "api.index")
				d.require(r.Get("/generator", generator.Index), "generator.index")
				d.require(r.Get("/generator/{table}", generator.Show), "generator.index")
				d.require(r.Post("/generator", generator.Store), "generator.index")
				d.require(r.Post("/generator/write", generator.Write), "generator.index", "generator.write")
			}
			for _, item := range resources {
				item.register(d, r, "app.")
			}
		})
	}
}

func jsonRequest(r *web.Request, next web.Next) *web.Response {
	r.Header.Set("Accept", "application/json")
	return next(r)
}

func (d *Catalog) authenticated(route *routing.Router) {
	route.Post("/logout", sessions.Destroy)
	route.Get("/me", profile.Show)
	route.Get("/me/login-logs", loginlogs.Mine)
	route.Get("/me/operation-logs", operationlogs.Mine)
	route.Get("/me/operation-logs/{id}", operationlogs.ShowMine)
	route.Get("/users/options", users.Options)
	route.Put("/profile", profile.Update)
	route.Put("/password", password.Update)
	route.Get("/dashboard", dashboard.Show)
	Channels(route)
	d.attachments(route)
	d.full(route.Get("/files", files.Index), "files.index")
	d.full(route.Get("/files/{id}", files.Show), "files.index")
	d.full(route.Get("/files/{id}/preview", files.Preview), "files.index")
	d.full(route.Post("/files/scan", files.Scan), "files.index", "files.scan")
	d.full(route.Patch("/files", files.Update), "files.index", "files.update")
	d.full(route.Delete("/files", files.Destroy), "files.index", "files.destroy")
	Messages(route)
	d.transfers(route)
	d.operations(route)
	d.require(route.Get("/service", monitor.Show), "service.index")
	d.require(route.Get("/cache", caches.Index), "cache.index")
	d.require(route.Delete("/cache", caches.Destroy), "cache.destroy")
	d.require(route.Get("/cache/{name}", caches.Show), "cache.show")
	d.require(route.Post("/cache/{name}", caches.Store), "cache.update")
	d.require(route.Patch("/cache/{name}", caches.Update), "cache.update")
	d.require(route.Delete("/cache/{name}", caches.Destroy), "cache.destroy")
	d.require(route.Get("/database", databases.Index), "database.index")
	d.require(route.Get("/database/{table}", databases.Show), "database.index")
	d.require(route.Post("/settings/groups", settings.SaveGroup), "settings.index", "settings.manage")
	d.require(route.Put("/settings/groups/{code}", settings.SaveGroup), "settings.index", "settings.manage")
	d.require(route.Delete("/settings/groups/{code}", settings.DestroyGroup), "settings.index", "settings.manage")
	d.require(route.Get("/settings/options", settings.Options), "settings.index")
	d.require(route.Put("/settings/options", settings.UpdateOptions), "settings.index", "settings.update")
	d.require(route.Get("/settings", settings.Show), "settings.index")
	d.require(route.Put("/settings", settings.Update), "settings.index", "settings.update")
	d.require(route.Post("/settings/test-storage", settings.TestStorage), "settings.index", "settings.test-storage").Middleware(middleware.ThrottlePerMinute(3).WithBucket("admin.settings.test-storage"))
	d.require(route.Post("/settings/test-mail", testmail.Store), "settings.index", "settings.test-mail").Middleware(middleware.ThrottlePerMinute(3).WithBucket("admin.settings.test-mail"))
	d.require(route.Post("/settings/telegram-chats", settings.TelegramChats), "settings.index", "settings.update").Middleware(middleware.ThrottlePerMinute(6).WithBucket("admin.settings.telegram-chats"))
	d.require(route.Post("/settings/test-telegram", settings.TestTelegram), "settings.index", "settings.test-telegram").Middleware(middleware.ThrottlePerMinute(3).WithBucket("admin.settings.test-telegram"))
	d.require(route.Get("/settings/test-telegram/{id}", settings.TelegramStatus), "settings.index", "settings.test-telegram")

	Resource{Name: "users", Model: models.AdminUser{}, Input: users.Input{}, Index: users.Index, Show: users.Show, Store: users.Store, Update: users.Update, Destroy: users.Destroy}.register(d, route, "admin.")
	d.require(route.Delete("/users/{id}/cache", users.DestroyCache), "users.cache")
	Resource{Name: "roles", Model: models.AdminRole{}, Input: roles.Input{}, Index: roles.Index, Show: roles.Show, Store: roles.Store, Update: roles.Update, Destroy: roles.Destroy}.register(d, route, "admin.")
	Resource{Name: "departments", Model: models.AdminDepartment{}, Input: departments.Input{}, Index: departments.Index, Show: departments.Show, Store: departments.Store, Update: departments.Update, Destroy: departments.Destroy}.register(d, route, "admin.")
	Resource{Name: "positions", Model: models.AdminPosition{}, Input: positions.Input{}, Index: positions.Index, Show: positions.Show, Store: positions.Store, Update: positions.Update, Destroy: positions.Destroy}.register(d, route, "admin.")

	route.Get("/menus", menus.Index)
	d.require(route.Post("/menus", menus.Store), "menus.store")
	d.require(route.Get("/menus/{id}", menus.Show), "menus.index")
	d.require(route.Patch("/menus/{id}", menus.Update), "menus.update")
	d.require(route.Put("/menus/{id}", menus.Update), "menus.update")
	d.require(route.Delete("/menus/{id}", menus.Destroy), "menus.destroy")
	d.require(route.Delete("/menus", menus.Destroy), "menus.destroy")
	d.require(route.Get("/permissions", permissions.Index), "roles.index")
	logs := func(path string, index, destroy web.Handler) {
		d.require(route.Get("/"+path, index), path+".index")
		d.require(route.Delete("/"+path, destroy), path+".index", path+".destroy")
		d.require(route.Delete("/"+path+"/{id}", destroy), path+".index", path+".destroy")
	}
	logs("login-logs", loginlogs.Index, loginlogs.Destroy)
	logs("operation-logs", operationlogs.Index, operationlogs.Destroy)
	d.require(route.Get("/operation-logs/{id}", operationlogs.Show), "operation-logs.index")
	logs("mail-logs", maillogs.Index, maillogs.Destroy)
	d.require(route.Get("/devices/overview", devices.Overview), "devices.index")
	d.require(route.Get("/devices/retention", devices.Retention), "devices.index")
	d.full(route.Get("/devices/errors", devices.Errors), "devices.index", "devices.errors")
	d.full(route.Get("/devices", devices.Index), "devices.index", "devices.detail")
	d.full(route.Get("/devices/{id}", devices.Show), "devices.index", "devices.detail")
	d.full(route.Get("/devices/{id}/identifier", devices.Identifier), "devices.index", "devices.detail", "devices.identifier")
	d.require(route.Get("/queues", queues.Index), "queues.index")
	d.require(route.Get("/queues/workers", queueworkers.Index), "queues.index")
	d.require(route.Get("/queues/metrics", queuemetrics.Index), "queues.index")
	d.require(route.Get("/queues/failures", queuefailures.Index), "queues.index")
	d.require(route.Post("/queues/failures/{id}/retry", queuefailures.Retry), "queues.index", "queues.retry")
	d.require(route.Delete("/queues/failures/{id}", queuefailures.Destroy), "queues.index", "queues.destroy")
	d.require(route.Get("/queues/slow-jobs", slowjobs.Index), "queues.index")
	d.require(route.Get("/queues/batches", queuebatches.Index), "queues.index")
}

func (d *Catalog) require(route *routing.Route, keys ...string) *routing.Route {
	for i, key := range keys {
		keys[i] = "admin." + key
		route.Middleware(Can(keys[i]))
	}
	return d.Record(route, keys...)
}

func (d *Catalog) full(route *routing.Route, keys ...string) {
	for i, key := range keys {
		keys[i] = "admin." + key
		route.Middleware(fullAccess(keys[i]))
	}
	d.Record(route, keys...)
}

func Can(key string) web.Middleware {
	return web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
		if err := auth.Authorize(r, models.Access(key)); err != nil {
			return web.Fail(err)
		}
		return next(r)
	})
}

func fullAccess(key string) web.Middleware {
	return web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
		if !models.CurrentUser(r).CanAll(key) {
			return web.Fail(web.Errorf(403, "该操作需要全部数据权限"))
		}
		return next(r)
	})
}

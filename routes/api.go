package routes

import (
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/middleware"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers/caches"
	"github.com/dawnim/laravel-go-server/handlers/captcha"
	"github.com/dawnim/laravel-go-server/handlers/dashboard"
	"github.com/dawnim/laravel-go-server/handlers/databases"
	"github.com/dawnim/laravel-go-server/handlers/departments"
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

func Admin(resources []Resource) func(*routing.Router, *config.Config) {
	return func(route *routing.Router, cfg *config.Config) {
		admin := route.Prefix("/admin").Middleware(web.MiddlewareFunc(jsonRequest))
		admin.Get("/site", site.Show)
		admin.Get("/site/logo", site.Logo)
		admin.Get("/captcha", captcha.Show).Middleware(middleware.ThrottlePerMinute(60))
		admin.Post("/login", sessions.Store).Middleware(middleware.ThrottlePerMinute(30))
		admin.Middleware(auth.Via(services.Authenticate)).Group(func(r *routing.Router) {
			authenticated(r)
			if cfg.App.Env == config.Local {
				r.Middleware(can("generator.index")).Group(func(g *routing.Router) {
					g.Get("/generator", generator.Index)
					g.Get("/generator/{table}", generator.Show)
					g.Post("/generator", generator.Store)
					g.Post("/generator/write", generator.Write).Middleware(can("generator.write"))
				})
			}
			for _, item := range resources {
				item.register(r, "app.")
			}
		})
	}
}

func jsonRequest(r *web.Request, next web.Next) *web.Response {
	r.Header.Set("Accept", "application/json")
	return next(r)
}

func authenticated(route *routing.Router) {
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
	Attachments(route)
	Messages(route)
	Transfers(route)
	Operations(route)
	route.Get("/service", monitor.Show).Middleware(can("service.index"))
	route.Get("/cache", caches.Index).Middleware(can("cache.index"))
	route.Delete("/cache", caches.Destroy).Middleware(can("cache.destroy"))
	route.Get("/cache/{name}", caches.Show).Middleware(can("cache.show"))
	route.Post("/cache/{name}", caches.Store).Middleware(can("cache.update"))
	route.Patch("/cache/{name}", caches.Update).Middleware(can("cache.update"))
	route.Delete("/cache/{name}", caches.Destroy).Middleware(can("cache.destroy"))
	route.Get("/database", databases.Index).Middleware(can("database.index"))
	route.Get("/database/{table}", databases.Show).Middleware(can("database.index"))
	route.Post("/settings/groups", settings.SaveGroup).Middleware(can("settings.index"), can("settings.manage"))
	route.Put("/settings/groups/{code}", settings.SaveGroup).Middleware(can("settings.index"), can("settings.manage"))
	route.Delete("/settings/groups/{code}", settings.DestroyGroup).Middleware(can("settings.index"), can("settings.manage"))
	route.Get("/settings/options", settings.Options).Middleware(can("settings.index"))
	route.Put("/settings/options", settings.UpdateOptions).Middleware(can("settings.index"), can("settings.update"))
	route.Get("/settings", settings.Show).Middleware(can("settings.index"))
	route.Put("/settings", settings.Update).Middleware(can("settings.index"), can("settings.update"))
	route.Post("/settings/test-mail", testmail.Store).Middleware(can("settings.index"), can("settings.test-mail"), middleware.ThrottlePerMinute(3))

	resource(route, "users", users.Index, users.Show, users.Store, users.Update, users.Destroy)
	route.Delete("/users/{id}/cache", users.DestroyCache).Middleware(can("users.cache"))
	resource(route, "roles", roles.Index, roles.Show, roles.Store, roles.Update, roles.Destroy)
	resource(route, "departments", departments.Index, departments.Show, departments.Store, departments.Update, departments.Destroy)
	resource(route, "positions", positions.Index, positions.Show, positions.Store, positions.Update, positions.Destroy)

	route.Get("/menus", menus.Index)
	route.Post("/menus", menus.Store).Middleware(can("menus.store"))
	route.Get("/menus/{id}", menus.Show).Middleware(can("menus.index"))
	route.Patch("/menus/{id}", menus.Update).Middleware(can("menus.update"))
	route.Put("/menus/{id}", menus.Update).Middleware(can("menus.update"))
	route.Delete("/menus/{id}", menus.Destroy).Middleware(can("menus.destroy"))
	route.Delete("/menus", menus.Destroy).Middleware(can("menus.destroy"))
	route.Get("/permissions", permissions.Index).Middleware(can("roles.index"))
	logs := func(path string, index, destroy web.Handler) {
		route.Get("/"+path, index).Middleware(can(path + ".index"))
		route.Delete("/"+path, destroy).Middleware(can(path+".index"), can(path+".destroy"))
		route.Delete("/"+path+"/{id}", destroy).Middleware(can(path+".index"), can(path+".destroy"))
	}
	logs("login-logs", loginlogs.Index, loginlogs.Destroy)
	logs("operation-logs", operationlogs.Index, operationlogs.Destroy)
	route.Get("/operation-logs/{id}", operationlogs.Show).Middleware(can("operation-logs.index"))
	logs("mail-logs", maillogs.Index, maillogs.Destroy)
	route.Middleware(can("queues.index")).Group(func(route *routing.Router) {
		route.Get("/queues", queues.Index)
		route.Get("/queues/workers", queueworkers.Index)
		route.Get("/queues/metrics", queuemetrics.Index)
		route.Get("/queues/failures", queuefailures.Index)
		route.Post("/queues/failures/{id}/retry", queuefailures.Retry).Middleware(can("queues.retry"))
		route.Delete("/queues/failures/{id}", queuefailures.Destroy).Middleware(can("queues.destroy"))
		route.Get("/queues/slow-jobs", slowjobs.Index)
		route.Get("/queues/batches", queuebatches.Index)
	})
}

func can(key string) web.Middleware {
	return Can("admin." + key)
}

func Can(key string) web.Middleware {
	return web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
		if err := auth.Authorize(r, models.Access(key)); err != nil {
			return web.Fail(err)
		}
		return next(r)
	})
}

func resource(route *routing.Router, name string, index, show, store, update, destroy web.Handler) {
	Resource{Name: name, Index: index, Show: show, Store: store, Update: update, Destroy: destroy}.register(route, "admin.")
}

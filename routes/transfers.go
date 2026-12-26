package routes

import (
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers/transfers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func Transfers(route *routing.Router) {
	TransferResource(route, services.PositionsSheet)
	route.Get("/exports", transfers.Index)
	route.Get("/exports/{id}/download", transfers.Download)
	route.Get("/transfers/{id}", transfers.Show)
	route.Post("/transfers/{id}/cancel", transfers.Cancel)
	route.Post("/transfers/{id}/retry", transfers.Retry)
}

func TransferResource(route *routing.Router, spec services.TransferResource) {
	resource := transfers.Resource{Sheet: spec}
	path := "/" + spec.Name
	allow := func(kind string) web.Middleware {
		return web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
			user := models.CurrentUser(r)
			if user == nil {
				return web.Fail(web.Errorf(401, "请先登录"))
			}
			t := models.AdminTransfer{UserID: user.ID, Resource: spec.Name, Kind: kind}
			if _, err := services.TransferFor(r, user, t); err != nil {
				return web.Fail(err)
			}
			return next(r)
		})
	}
	route.Middleware(allow("import")).Group(func(r *routing.Router) {
		r.Get(path+"/import-template", resource.Template)
		r.Post(path+"/imports", resource.Import).Limits(web.Limits{Uploads: 32 << 20, Files: 1})
		r.Get(path+"/imports", resource.Imports)
	})
	route.Post(path+"/exports", resource.Export).Middleware(allow("export"))
}

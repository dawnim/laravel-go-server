package routes

import (
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers/transfers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func (d *Catalog) transfers(route *routing.Router) {
	d.transferResource(route, services.PositionsSheet, "admin.positions")
	route.Get("/exports", transfers.Index)
	route.Get("/exports/{id}/download", transfers.Download)
	route.Get("/transfers/{id}", transfers.Show)
	route.Post("/transfers/{id}/cancel", transfers.Cancel)
	route.Post("/transfers/{id}/retry", transfers.Retry)
}

func (d *Catalog) transferResource(route *routing.Router, spec services.TransferResource, key string) {
	resource := transfers.Resource{Sheet: spec}
	path := "/" + spec.Name
	allow := web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
		user := models.CurrentUser(r)
		t := models.AdminTransfer{UserID: user.ID, Resource: spec.Name, Kind: "import"}
		if _, err := services.TransferFor(r, user, t); err != nil {
			return web.Fail(err)
		}
		return next(r)
	})
	record := func(r *routing.Route, kind string) *routing.Route {
		return d.Record(r, key+".index", key+"."+kind)
	}
	imports := route.Middleware(allow)
	record(imports.Get(path+"/import-template", resource.Template), "import")
	record(imports.Post(path+"/imports", resource.Import), "import").Limits(web.Limits{Uploads: 32 << 20, Files: 1})
	record(imports.Get(path+"/imports", resource.Imports), "import")
	record(route.Post(path+"/exports", resource.Export), "export")
}

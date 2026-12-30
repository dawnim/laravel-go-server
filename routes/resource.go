package routes

import (
	"path"

	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

// Resource uses one name for the route, menu and abilities.
type Resource struct {
	Search                                  []string
	Model, Input                            any
	NoUpdateBody                            bool
	Fields                                  []models.FieldPermission
	Transfer                                *services.TransferResource
	Name, Title, ParentKey, Icon, Directory string
	Index, Show, Store, Update, Destroy     web.Handler
}

func (a Resource) Menu() models.AdminMenu {
	return models.AdminMenu{Fields: a.Fields, Key: "app." + a.Name, Title: a.Title, Path: path.Join("/", a.Directory, a.Name), Icon: a.Icon, Type: "page", ParentKey: a.ParentKey, Sort: 500, Transfers: a.Transfer != nil}
}

func (a Resource) register(d *Catalog, route *routing.Router, prefix string) {
	if a.Transfer != nil {
		d.transferResource(route, *a.Transfer, prefix+a.Name)
	}
	path := "/" + a.Name
	if len(a.Fields) > 0 {
		route = route.Middleware(a.policy(prefix + a.Name))
	}
	d.Resources["/admin"+path] = a
	item := path + "/{id}"
	allow := func(route *routing.Route, action string) {
		key := prefix + a.Name + "." + action
		d.Record(route, key).Middleware(Can(key))
	}
	allow(route.Get(path, a.Index), "index")
	allow(route.Get(item, a.Show), "index")
	allow(route.Post(path, a.Store), "store")
	allow(route.Put(item, a.Update), "update")
	allow(route.Patch(item, a.Update), "update")
	allow(route.Delete(item, a.Destroy), "destroy")
	allow(route.Delete(path, a.Destroy), "destroy")
}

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
	NoMenu                                  bool
	Transfer                                *services.TransferResource
	Name, Title, ParentKey, Icon, Directory string
	Index, Show, Store, Update, Destroy     web.Handler
}

func (a Resource) Menu() models.AdminMenu {
	return models.AdminMenu{Key: "app." + a.Name, Title: a.Title, Path: path.Join("/", a.Directory, a.Name), Icon: a.Icon, Type: "page", ParentKey: a.ParentKey, Sort: 500, Transfers: a.Transfer != nil}
}

func (a Resource) register(route *routing.Router, prefix string) {
	if a.Transfer != nil {
		TransferResource(route, *a.Transfer)
	}
	path := "/" + a.Name
	item := path + "/{id}"
	key := prefix + a.Name + "."
	route.Get(path, a.Index).Middleware(Can(key + "index"))
	route.Get(item, a.Show).Middleware(Can(key + "index"))
	route.Post(path, a.Store).Middleware(Can(key + "store"))
	route.Put(item, a.Update).Middleware(Can(key + "update"))
	route.Patch(item, a.Update).Middleware(Can(key + "update"))
	route.Delete(item, a.Destroy).Middleware(Can(key + "destroy"))
	route.Delete(path, a.Destroy).Middleware(Can(key + "destroy"))
}

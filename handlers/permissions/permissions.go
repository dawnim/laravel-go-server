package permissions

import (
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func Index(r *web.Request) *web.Response {
	items, err := services.Menus(r)
	if err != nil {
		return web.Fail(err)
	}
	me := models.CurrentUser(r)
	return handlers.OK(assignable(services.MenuTree(items, me, true), me))
}

func assignable(items []models.AdminMenu, me *models.AdminUser) []services.Permission {
	allowed := make([]services.Permission, 0, len(items))
	for _, item := range items {
		node := services.Permission{Key: item.Key, Title: item.Title, Type: item.Type}
		if item.Type == "directory" || item.Type == "page" {
			node.Children = assignable(item.Children, me)
			node.FieldPermissions = item.FieldGrants(me.CanAll)
			if len(node.Children) == 0 && len(node.FieldPermissions) == 0 {
				continue
			}
		} else {
			node.Key = models.MenuPermission(item.Key, item.Type)
			if !me.MayGrantPermission(node.Key) {
				continue
			}
		}
		allowed = append(allowed, node)
	}
	return allowed
}

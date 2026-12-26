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

type permission struct {
	Key      string       `json:"key"`
	Title    string       `json:"title"`
	Type     string       `json:"type"`
	Children []permission `json:"children,omitempty"`
}

func assignable(items []models.AdminMenu, me *models.AdminUser) []permission {
	allowed := make([]permission, 0, len(items))
	for _, item := range items {
		node := permission{Key: item.Key, Title: item.Title, Type: item.Type}
		if item.Type == "directory" || item.Type == "page" {
			node.Children = assignable(item.Children, me)
			if len(node.Children) == 0 {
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

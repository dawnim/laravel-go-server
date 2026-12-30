package routes

import (
	"go.laravel.com/routing"

	"github.com/dawnim/laravel-go-server/handlers/conversations"
	"github.com/dawnim/laravel-go-server/handlers/messages"
	"github.com/dawnim/laravel-go-server/handlers/notifications"
)

// Messages mounts the signed-in administrator's personal inbox.
func Messages(route *routing.Router) {
	route.Get("/conversations", conversations.Index)
	route.Patch("/conversations/{id}/read", conversations.Read)
	route.Get("/messages", messages.Index)
	route.Post("/messages", messages.Store)
	route.Get("/notifications", notifications.Index)
	route.Patch("/notifications/read", notifications.ReadAll)
	route.Patch("/notifications/{id}/read", notifications.Read)
	route.Get("/unread", notifications.Unread)
}

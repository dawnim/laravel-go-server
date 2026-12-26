package routes

import (
	"go.laravel.com/broadcast"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func Channels(route *routing.Router) {
	var channels routing.Channels
	channels.Via("reverb")
	channels.PresenceRequest("admin.{id}", func(r *web.Request) (*broadcast.Member, error) {
		user := models.CurrentUser(r)
		if user == nil || user.AuthIdentifier() != r.PathValue("id") {
			return nil, nil
		}
		return &broadcast.Member{ID: services.MemberID(user.ID, user.SessionID), Info: struct{}{}}, nil
	})
	route.Post("/broadcasting/auth", channels.Authorize)
}

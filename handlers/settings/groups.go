package settings

import (
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/services"
)

func SaveGroup(r *web.Request) *web.Response {
	input, err := r.Bind[services.SettingGroup]()
	if err != nil {
		return web.Fail(err)
	}
	return handlers.Result(nil, services.ChangeSettingGroup(r, r.PathValue("code"), input.Revision, &input))
}

func DestroyGroup(r *web.Request) *web.Response {
	return handlers.Result(nil, services.ChangeSettingGroup(r, r.PathValue("code"), r.URL.Query().Get("revision"), nil))
}

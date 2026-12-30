package settings

import (
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/services"
)

func Options(r *web.Request) *web.Response {
	return handlers.Result(services.OptionGroups(r))
}

func UpdateOptions(r *web.Request) *web.Response {
	input, err := r.Bind[services.OptionsInput]()
	if err != nil {
		return web.Fail(err)
	}
	if len(input.Values) == 0 {
		return handlers.Error(422, "请提交需要修改的配置项")
	}
	if err := services.UpdateOptions(r, input); err != nil {
		return web.Fail(err)
	}
	return Options(r)
}

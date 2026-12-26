package site

import (
	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func Show(r *web.Request) *web.Response {
	s, err := services.Settings(r)
	if err != nil {
		return web.Fail(err)
	}
	return handlers.OK(map[string]string{"title": s.Title, "subtitle": s.Subtitle, "logo": s.Logo})
}

// Logo 仅公开已保存的站点图标，外部请求不能指定附件。
func Logo(r *web.Request) *web.Response {
	image, err := model.Query[models.AdminAttachment]().WhereEq("owner_type", "admin").WhereEq("scope", "logo").First(r)
	if err != nil {
		return web.Fail(err)
	}
	f, err := model.Find[models.AdminFile](r, image.FileID)
	if err != nil {
		return web.Fail(err)
	}
	disk, err := services.PrivateDisk(r, f.Disk)
	if err != nil {
		return web.Fail(err)
	}
	return web.DiskFile(disk, f.Path).WithHeader("Content-Type", f.Mime).WithHeader("Cache-Control", "public, no-cache").WithHeader("X-Content-Type-Options", "nosniff")
}

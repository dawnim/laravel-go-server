package attachments

import (
	"slices"

	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func Share(r *web.Request) *web.Response {
	id, err := handlers.ID(r)
	if err != nil {
		return web.Fail(err)
	}
	name, err := services.SetAttachmentShare(r, id, true)
	if err != nil {
		return web.Fail(err)
	}
	return handlers.OK(map[string]string{"url": "/media/" + name})
}

func Revoke(r *web.Request) *web.Response {
	id, err := handlers.ID(r)
	if err != nil {
		return web.Fail(err)
	}
	if _, err := services.SetAttachmentShare(r, id, false); err != nil {
		return web.Fail(err)
	}
	return web.NoContent()
}

func Public(r *web.Request) *web.Response {
	name := r.PathValue("name")
	item, err := services.SharedAttachment(r, name)
	if err != nil {
		return web.Fail(err)
	}
	file, err := model.Find[models.AdminFile](r, item.FileID)
	if err != nil {
		return web.Fail(err)
	}
	disk, err := services.PrivateDisk(r, file.Disk)
	if err != nil {
		return web.Fail(err)
	}
	if slices.Contains(services.ImageTypes, file.Mime) {
		return web.DiskFile(disk, file.Path).WithHeader("Content-Type", file.Mime).
			WithHeader("Content-Disposition", "inline; filename="+name).WithHeader("Cache-Control", "no-store")
	}
	return web.DiskDownload(disk, file.Path, item.Name).WithHeader("Content-Type", "application/octet-stream").
		WithHeader("Cache-Control", "no-store")
}

func Resolve(r *web.Request, o services.Owner) *web.Response {
	var in struct {
		Path       string `json:"path"`
		Scope      string `json:"scope"`
		CategoryID *int64 `json:"category_id"`
	}
	if err := r.BindInto(&in); err != nil {
		return web.Fail(err)
	}
	return handlers.Result(o.ResolveShare(r, in.Path, services.FileInfo{Scope: in.Scope, CategoryID: in.CategoryID}))
}

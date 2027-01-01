package uploads

import (
	"strconv"

	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/handlers/attachments"
	"github.com/dawnim/laravel-go-server/services"
)

func Store(r *web.Request, o services.Owner) *web.Response {
	in, err := r.Bind[services.FileInfo]()
	if err != nil {
		return web.Fail(err)
	}
	return handlers.Result(o.Progress(r, in))
}

func Part(r *web.Request, o services.Owner) *web.Response {
	index, err := strconv.Atoi(r.PathValue("index"))
	if err != nil {
		return handlers.Error(422, "分片序号无效")
	}
	var in struct {
		File *web.Upload `json:"file"`
		Size int64       `json:"size"`
	}
	if err := r.BindInto(&in); err != nil {
		return web.Fail(err)
	}
	return handlers.Result(nil, o.UploadPart(r, r.PathValue("sha256"), in.Size, index, in.File))
}

func Complete(r *web.Request, o services.Owner) *web.Response {
	in, err := r.Bind[services.FileInfo]()
	if err != nil {
		return web.Fail(err)
	}
	return attachments.Result(o.CompleteUpload(r, in))
}

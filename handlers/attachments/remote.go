package attachments

import (
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/services"
)

type RemoteInput struct {
	URL        string `json:"url"`
	CategoryID *int64 `json:"category_id"`
	Scope      string `json:"scope"`
}

func Remote(r *web.Request, owner services.Owner) *web.Response {
	in, err := r.Bind[RemoteInput]()
	if err != nil {
		return web.Fail(err)
	}
	return handlers.Result(owner.ImportImage(r, in.URL, services.FileInfo{CategoryID: in.CategoryID, Scope: in.Scope}))
}

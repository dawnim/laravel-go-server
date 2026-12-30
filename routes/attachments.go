package routes

import (
	"go.laravel.com/middleware"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers/attachmentcategories"
	"github.com/dawnim/laravel-go-server/handlers/attachments"
	"github.com/dawnim/laravel-go-server/handlers/uploads"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func (d *Catalog) attachments(route *routing.Router) {

	d.require(route.Post("/attachments/{id}/share", attachments.Share), "attachments.download", "attachments.share")
	d.require(route.Delete("/attachments/{id}/share", attachments.Revoke), "attachments.download", "attachments.share")
	attachmentRoutes(d, route, "admin", func(r *web.Request) services.Owner {
		return services.Owner{Type: "admin", ID: models.CurrentUser(r).ID}
	})
}

// UserAttachments belongs in the host's authenticated API group. A user
// resolver cannot accidentally expose the admin attachment library.
func UserAttachments(route *routing.Router, owner func(*web.Request) services.Owner) {
	attachmentRoutes(nil, route, "user", owner)
}

func attachmentRoutes(d *Catalog, route *routing.Router, kind string, owner func(*web.Request) services.Owner) {
	scoped := func(handler func(*web.Request, services.Owner) *web.Response) web.Handler {
		return func(r *web.Request) *web.Response {
			o := owner(r)
			if o.ID <= 0 || o.Type != kind {
				return web.Fail(web.Errorf(401, "未登录"))
			}
			return handler(r, o)
		}
	}

	// Personal uploads and authorized downloads also serve chat and profile forms.
	management := func(r *routing.Route, action string) {
		if kind == "admin" {
			d.require(r, "attachments."+action)
		}
	}
	management(route.Get("/attachment-categories", scoped(attachmentcategories.Index)), "index")
	management(route.Post("/attachment-categories", scoped(attachmentcategories.Store)), "categories")
	management(route.Put("/attachment-categories/{id}", scoped(attachmentcategories.Update)), "categories")
	management(route.Delete("/attachment-categories/{id}", scoped(attachmentcategories.Destroy)), "categories")
	management(route.Get("/attachment-disks", scoped(attachments.Disks)), "index")
	management(route.Get("/attachments", scoped(attachments.Index)), "index")
	management(route.Patch("/attachments", scoped(attachments.Move)), "update")
	management(route.Delete("/attachments", scoped(attachments.DestroyMany)), "destroy")
	route.Post("/attachments/resolve", scoped(attachments.Resolve))
	route.Post("/attachments/remote", scoped(attachments.Remote)).Middleware(middleware.ThrottlePerMinute(20))
	route.Post("/attachments", scoped(attachments.Store)).Limits(web.Limits{Uploads: services.DirectUploadSize + (128 << 10), Files: 1})
	route.Post("/attachments/preflight", scoped(attachments.Preflight))
	route.Get("/attachments/{id}/download", scoped(attachments.Download))
	management(route.Put("/attachments/{id}", scoped(attachments.Update)), "update")
	management(route.Delete("/attachments/{id}", scoped(attachments.Destroy)), "destroy")
	route.Post("/attachments/uploads", scoped(uploads.Store))
	route.Post("/attachments/uploads/complete", scoped(uploads.Complete))
	route.Post("/attachments/uploads/{sha256}/{index}", scoped(uploads.Part)).Limits(web.Limits{Uploads: services.UploadPartSize + (128 << 10), Files: 1})
}

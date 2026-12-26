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

func Attachments(route *routing.Router) {
	attachmentRoutes(route, "admin", func(r *web.Request) services.Owner {
		return services.Owner{Type: "admin", ID: models.CurrentUser(r).ID}
	})
}

// UserAttachments belongs in the host's authenticated API group. A user
// resolver cannot accidentally expose the admin attachment library.
func UserAttachments(route *routing.Router, owner func(*web.Request) services.Owner) {
	attachmentRoutes(route, "user", owner)
}

func attachmentRoutes(route *routing.Router, kind string, owner func(*web.Request) services.Owner) {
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
	management := func(action string) *routing.Router {
		if kind == "admin" {
			return route.Middleware(can("attachments." + action))
		}
		return route
	}
	management("index").Get("/attachment-categories", scoped(attachmentcategories.Index))
	management("categories").Post("/attachment-categories", scoped(attachmentcategories.Store))
	management("categories").Put("/attachment-categories/{id}", scoped(attachmentcategories.Update))
	management("categories").Delete("/attachment-categories/{id}", scoped(attachmentcategories.Destroy))
	management("index").Get("/attachment-disks", scoped(attachments.Disks))
	management("index").Get("/attachments", scoped(attachments.Index))
	management("update").Patch("/attachments", scoped(attachments.Move))
	management("destroy").Delete("/attachments", scoped(attachments.DestroyMany))
	management("store").Post("/attachments/remote", scoped(attachments.Remote)).Middleware(middleware.ThrottlePerMinute(20))
	route.Post("/attachments", scoped(attachments.Store)).Limits(web.Limits{Uploads: services.DirectUploadSize + (128 << 10), Files: 1})
	route.Post("/attachments/preflight", scoped(attachments.Preflight))
	route.Get("/attachments/{id}/download", scoped(attachments.Download))
	management("update").Put("/attachments/{id}", scoped(attachments.Update))
	management("destroy").Delete("/attachments/{id}", scoped(attachments.Destroy))
	route.Post("/attachments/uploads", scoped(uploads.Store))
	route.Post("/attachments/uploads/complete", scoped(uploads.Complete))
	route.Post("/attachments/uploads/{sha256}/{index}", scoped(uploads.Part)).Limits(web.Limits{Uploads: services.UploadPartSize + (128 << 10), Files: 1})
}

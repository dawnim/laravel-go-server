package notifications

import (
	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

type Filters struct {
	Page    int   `json:"page"`
	PerPage *int  `json:"per_page"`
	AfterID int64 `json:"after_id"`
	Unread  bool  `json:"unread"`
}

func Index(r *web.Request) *web.Response {
	f, err := r.Query[Filters]()
	if err != nil {
		return web.Fail(err)
	}
	q := model.Query[models.AdminNotification]().WhereEq("user_id", models.CurrentUser(r).ID)
	if f.Unread {
		q = q.WhereEq("read_at", 0)
	}
	if f.AfterID > 0 {
		q = q.WhereGt("id", f.AfterID).OrderBy("id")
	} else {
		q = q.OrderByDesc("id")
	}
	return handlers.Result(handlers.List(r, q, handlers.Filters{Page: f.Page, PerPage: f.PerPage}))
}

func Read(r *web.Request) *web.Response {
	id, err := handlers.ID(r)
	if err != nil {
		return web.Fail(err)
	}
	return handlers.Result(nil, services.ReadNotifications(r, models.CurrentUser(r).ID, id))
}
func ReadAll(r *web.Request) *web.Response {
	return handlers.Result(nil, services.ReadNotifications(r, models.CurrentUser(r).ID, 0))
}

func Unread(r *web.Request) *web.Response {
	id := models.CurrentUser(r).ID
	notifications, err := model.Query[models.AdminNotification]().WhereEq("user_id", id).WhereEq("read_at", 0).Count(r)
	if err != nil {
		return web.Fail(err)
	}
	messages, err := model.Query[models.AdminMessage]().WhereEq("receiver_id", id).WhereEq("read_at", 0).Count(r)
	return handlers.Result(map[string]int{"notifications": notifications, "messages": messages}, err)
}

package messages

import (
	"slices"

	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

type Filters struct {
	PeerID   int64 `json:"peer_id"`
	BeforeID int64 `json:"before_id"`
	AfterID  int64 `json:"after_id"`
	PerPage  int   `json:"per_page"`
}

func Index(r *web.Request) *web.Response {
	f, err := r.Query[Filters]()
	if err != nil {
		return web.Fail(err)
	}
	if f.PeerID <= 0 || f.BeforeID < 0 || f.AfterID < 0 || f.BeforeID > 0 && f.AfterID > 0 {
		return handlers.Error(422, "请选择会话及有效游标")
	}
	id := models.CurrentUser(r).ID
	q := model.Query[models.AdminMessage]().WhereGroup(func(q *model.Builder[models.AdminMessage]) *model.Builder[models.AdminMessage] {
		return q.WhereEq("sender_id", id).WhereEq("receiver_id", f.PeerID).OrWhereGroup(func(q *model.Builder[models.AdminMessage]) *model.Builder[models.AdminMessage] {
			return q.WhereEq("sender_id", f.PeerID).WhereEq("receiver_id", id)
		})
	})
	if f.AfterID > 0 {
		q = q.WhereGt("id", f.AfterID).OrderBy("id")
	} else {
		if f.BeforeID > 0 {
			q = q.WhereLt("id", f.BeforeID)
		}
		q = q.OrderByDesc("id")
	}
	limit := f.PerPage
	if limit <= 0 {
		limit = 30
	}
	limit = min(100, limit)
	rows, err := q.Limit(limit + 1).Get(r)
	if err != nil {
		return web.Fail(err)
	}
	more := len(rows) > limit
	if more {
		rows = rows[:limit]
	}
	if f.AfterID == 0 {
		slices.Reverse(rows)
	}
	if err := services.LoadMessageFiles(r, rows); err != nil {
		return web.Fail(err)
	}
	return handlers.OK(map[string]any{"items": rows, "has_more": more})
}

func Store(r *web.Request) *web.Response {
	f, err := r.Bind[services.SendMessageInput]()
	if err != nil {
		return web.Fail(err)
	}
	return handlers.Result(services.SendMessage(r, models.CurrentUser(r).ID, f))
}

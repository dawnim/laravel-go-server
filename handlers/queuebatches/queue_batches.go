package queuebatches

import (
	"cmp"
	"context"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
)

type filters struct {
	PerPage int `json:"per_page"`
}

type batch struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	TotalJobs   int    `json:"total_jobs"`
	PendingJobs int    `json:"pending_jobs"`
	FailedJobs  int    `json:"failed_jobs"`
	CreatedAt   int64  `json:"created_at"`
	FinishedAt  int64  `json:"finished_at"`
	CancelledAt int64  `json:"cancelled_at"`
}

func Index(r *web.Request) *web.Response {
	filter, err := r.Query[filters]()
	if err != nil {
		return web.Fail(err)
	}
	settings := config.From(r).Queue.Batches
	ctx := context.Context(r)
	if settings.Connection != "" {
		ctx = db.Connection(ctx, settings.Connection)
	}

	type row struct {
		ID                                 string
		Name                               *string
		TotalJobs, PendingJobs, FailedJobs int
		CreatedAt                          time.Time
		FinishedAt, CancelledAt            *time.Time
	}
	page := r.Page(min(max(cmp.Or(filter.PerPage, 20), 1), 100))
	rows, err := db.Table(settings.Table).
		Select("id", "name", "total_jobs", "pending_jobs", "failed_jobs", "created_at", "finished_at", "cancelled_at").
		OrderByDesc("created_at").OrderByDesc("id").Paginate[row](ctx, page)
	if err != nil {
		return web.Fail(err)
	}
	items := rows.Map(func(b row) batch {
		item := batch{
			ID: b.ID, CreatedAt: b.CreatedAt.Unix(),
			TotalJobs: b.TotalJobs, PendingJobs: b.PendingJobs, FailedJobs: b.FailedJobs,
		}
		if b.Name != nil {
			item.Name = *b.Name
		}
		if b.FinishedAt != nil {
			item.FinishedAt = b.FinishedAt.Unix()
		}
		if b.CancelledAt != nil {
			item.CancelledAt = b.CancelledAt.Unix()
		}

		return item
	})

	return handlers.OK(handlers.Page[batch]{
		Items: items.Items(), Total: rows.Total(), Page: rows.CurrentPage(), PerPage: rows.PerPage(),
	})
}

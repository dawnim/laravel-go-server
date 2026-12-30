package slowjobs

import (
	"cmp"

	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/services"
)

func Index(r *web.Request) *web.Response {
	f, err := r.Query[struct {
		Queue   string `json:"queue"`
		PerPage int    `json:"per_page"`
	}]()
	if err != nil {
		return web.Fail(err)
	}
	jobs, err := services.SlowJobs(r, f.Queue)
	if err != nil {
		return web.Fail(err)
	}
	page := r.Page(min(max(1, cmp.Or(f.PerPage, 20)), 100))
	total := len(jobs)
	start := min(page.Number-1, total) * page.Size
	return handlers.OK(handlers.Page[services.SlowJob]{
		Items: jobs[min(total, start):min(total, start+page.Size)], Total: total, Page: page.Number, PerPage: page.Size,
	})
}

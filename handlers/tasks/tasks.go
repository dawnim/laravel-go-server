package tasks

import (
	"cmp"
	"context"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/jobs"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

type Input struct {
	Name     string `json:"name"`
	Cron     string `json:"cron"`
	Timezone string `json:"timezone"`
	Enabled  bool   `json:"enabled"`
	Method   string `json:"method"`
	URL      string `json:"url"`
	Params   string `json:"params"`
	Timeout  int    `json:"timeout"`
	Retries  int    `json:"retries"`
	Overlap  string `json:"overlap"`
}

func Index(r *web.Request) *web.Response {
	items, err := services.Tasks(r)
	return handlers.Result(map[string]any{"items": items, "total": len(items)}, err)
}

func Logs(r *web.Request) *web.Response {
	input, err := r.Query[struct {
		From      int64  `json:"from"`
		Until     int64  `json:"until"`
		TaskID    int64  `json:"task_id"`
		Keyword   string `json:"keyword"`
		Status    string `json:"status"`
		Page      int    `json:"page"`
		PerPage   int    `json:"per_page"`
		SortOrder string `json:"sort_order"`
	}]()
	if err != nil {
		return web.Fail(err)
	}
	q := model.Query[models.AdminTaskLog]().WhereEqIf(input.Status != "", "status", input.Status)
	if input.SortOrder == "asc" {
		q = q.OrderBy("created_at").OrderBy("id")
	} else {
		q = q.OrderByDesc("created_at").OrderByDesc("id")
	}
	if input.From > 0 {
		q = q.WhereGe("created_at", input.From)
	}
	if input.Until > 0 {
		q = q.WhereLt("created_at", input.Until)
	}
	if input.TaskID > 0 {
		q = q.WhereEq("task_id", input.TaskID)
	}
	size := min(input.PerPage, 100)
	return handlers.Result(handlers.List(r, q, handlers.Filters{Page: input.Page, PerPage: &size, Keyword: input.Keyword}, "name"))
}

func DestroyLogs(r *web.Request) *web.Response {
	return handlers.PruneLogs[models.AdminTaskLog](r, "task-logs")
}

func Show(r *web.Request) *web.Response   { return handlers.Show[models.AdminTask](r) }
func Store(r *web.Request) *web.Response  { return save(r) }
func Update(r *web.Request) *web.Response { return save(r) }

func save(r *web.Request) *web.Response {
	f, err := r.Bind[Input]()
	if err != nil {
		return web.Fail(err)
	}
	return handlers.Save(r, "tasks", func(ctx context.Context, t *models.AdminTask) error {
		t.Name, t.Method, t.URL, t.Params = strings.TrimSpace(f.Name), f.Method, strings.TrimSpace(f.URL), f.Params
		t.Enabled, t.Timeout, t.Retries = f.Enabled, cmp.Or(f.Timeout, 10), f.Retries
		t.Overlap = f.Overlap
		t.Cron, t.Timezone = cmp.Or(f.Cron, "* * * * *"), cmp.Or(f.Timezone, "Asia/Shanghai")
		if err := services.ValidateTask(ctx, t); err != nil {
			return err
		}
		t.NextAt, err = services.NextRun(ctx, t.Cron, t.Timezone, t.Enabled)
		return err
	}, func(t models.AdminTask) int64 { return t.ID })
}

func Status(r *web.Request) *web.Response {
	input, err := r.Bind[struct {
		Enabled *bool `json:"enabled"`
	}]()
	if err != nil {
		return web.Fail(err)
	}
	if input.Enabled == nil {
		return web.Fail(web.Errorf(422, "请选择状态"))
	}
	return handlers.Save(r, "tasks", func(ctx context.Context, task *models.AdminTask) error {
		task.Enabled, task.NextAt = *input.Enabled, 0
		if !task.Enabled {
			return nil
		}
		if err := services.ValidateTask(ctx, task); err != nil {
			return err
		}
		task.NextAt, err = services.NextRun(ctx, task.Cron, task.Timezone, true)
		return err
	}, func(task models.AdminTask) int64 { return task.ID })
}

func Destroy(r *web.Request) *web.Response {
	return handlers.Destroy(r, "tasks", func(context.Context, models.AdminTask) error { return nil })
}

func Run(r *web.Request) *web.Response {
	id, err := handlers.ID(r)
	if err != nil {
		return web.Fail(err)
	}
	name, err := db.Table("admin_tasks").WhereEq("id", id).Value[string](db.Writer(r), "name")
	if err != nil {
		return web.Fail(err)
	}
	if err := services.Audit(r, r, "tasks", "run", id, nil, map[string]any{"name": name}); err != nil {
		return web.Fail(err)
	}
	return handlers.Result(jobs.DispatchTask(r, id, true))
}

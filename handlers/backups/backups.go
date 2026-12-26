package backups

import (
	"cmp"
	"context"
	"strings"

	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/jobs"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

type Input struct {
	Name       string `json:"name"`
	Connection string `json:"connection"`
	Timezone   string `json:"timezone"`
	Disk       string `json:"disk"`
	Time       string `json:"time"`
	Daily      *int   `json:"daily"`
	Weekly     *int   `json:"weekly"`
	Enabled    bool   `json:"enabled"`
}

func Index(r *web.Request) *web.Response {
	items, err := services.Backups(r)
	return handlers.Result(map[string]any{"items": items, "total": len(items)}, err)
}

func Plans(r *web.Request) *web.Response {
	items, err := model.Query[models.AdminBackupPlan]().OrderByDesc("id").Get(r)
	return handlers.Result(map[string]any{"items": items, "total": len(items)}, err)
}

func Show(r *web.Request) *web.Response   { return handlers.Show[models.AdminBackupPlan](r) }
func Store(r *web.Request) *web.Response  { return save(r) }
func Update(r *web.Request) *web.Response { return save(r) }

func save(r *web.Request) *web.Response {
	f, err := r.Bind[Input]()
	if err != nil {
		return web.Fail(err)
	}
	return handlers.Save(r, "backups", func(ctx context.Context, p *models.AdminBackupPlan) error {
		p.Name, p.Connection, p.Disk = strings.TrimSpace(f.Name), cmp.Or(f.Connection, "default"), cmp.Or(f.Disk, "local")
		p.Time, p.Timezone = cmp.Or(f.Time, "02:00"), cmp.Or(f.Timezone, "Asia/Shanghai")
		p.Daily, p.Weekly, p.Enabled = 7, 4, f.Enabled
		if f.Daily != nil {
			p.Daily = *f.Daily
		}
		if f.Weekly != nil {
			p.Weekly = *f.Weekly
		}
		return services.ValidatePlan(ctx, p)
	}, func(p models.AdminBackupPlan) int64 { return p.ID })
}

func Status(r *web.Request) *web.Response {
	input, err := r.Bind[struct {
		Enabled *bool `json:"enabled"`
	}]()
	if err != nil {
		return web.Fail(err)
	}
	if input.Enabled == nil {
		return handlers.Error(422, "请选择状态")
	}
	return handlers.Save(r, "backups", func(ctx context.Context, plan *models.AdminBackupPlan) error {
		plan.Enabled = *input.Enabled
		if !plan.Enabled {
			plan.NextAt = 0
			return nil
		}
		return services.ValidatePlan(ctx, plan)
	}, func(plan models.AdminBackupPlan) int64 { return plan.ID })
}

func Destroy(r *web.Request) *web.Response {
	return handlers.Destroy(r, "backups", func(context.Context, models.AdminBackupPlan) error { return nil })
}

func Run(r *web.Request) *web.Response {
	id, err := handlers.ID(r)
	if err != nil {
		return web.Fail(err)
	}
	plan, err := model.Find[models.AdminBackupPlan](r, id)
	if err != nil {
		return web.Fail(err)
	}
	if err := services.Audit(r, r, "backups", "run", id, nil, map[string]any{"connection": plan.Connection}); err != nil {
		return web.Fail(err)
	}
	return handlers.Result(jobs.StartBackup(r, plan, models.CurrentUser(r).ID))
}

func Restore(r *web.Request) *web.Response {
	f, err := r.Bind[struct {
		Confirm bool `json:"confirm"`
	}]()
	if err != nil {
		return web.Fail(err)
	}
	if !f.Confirm {
		return handlers.Error(422, "请确认用此备份覆盖当前数据库")
	}
	return handlers.Result(jobs.StartRestore(r, r.PathValue("id"), models.CurrentUser(r).ID))
}

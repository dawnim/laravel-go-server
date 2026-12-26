package commands

import (
	"context"
	"errors"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/schedule"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/jobs"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func RegisterOperations(r *laravel.Registrar, application func() laravel.Options) {
	env := r.Env()
	ops := &services.Operations{
		Application: application,
		Disks:       env.List("ADMIN_BACKUP_DISKS"), Hosts: env.List("ADMIN_TASK_HOSTS"), Version: env.String("APP_VERSION", "dev"),
	}
	if len(ops.Disks) == 0 {
		ops.Disks = []string{"local"}
	}
	r.Services(ops)
	r.Jobs(jobs.RunTask{}, jobs.RunBackup{})
	retention := env.Int("ADMIN_LOG_RETENTION_DAYS")
	r.Schedule(func(_ context.Context, s *schedule.Schedule) {
		ops.Schedule = s
		s.Call("admin:tasks", dispatchDue).EveryMinute().OnOneRunner()
		if retention > 0 {
			s.Call("admin:prune-logs", func(ctx context.Context) error {
				if busy, err := cache.Has(ctx, services.TempRestoring); err != nil || busy {
					return err
				}
				before := date.Now(ctx).UTC().AddDate(0, 0, -retention).Unix()
				for _, table := range []string{"admin_login_logs", "admin_operation_logs", "admin_mail_logs", "admin_task_logs"} {
					if _, err := services.DeleteLogBatches(ctx, db.Table(table).WhereLt("created_at", before), nil); err != nil {
						return err
					}
				}
				return nil
			}).DailyAt("03:00").WithoutOverlapping().OnOneRunner()
		}
	})
	r.Middleware(func(m *laravel.Middleware) {
		m.Global = append(m.Global, web.MiddlewareFunc(restoreGuard))
	})
}

func restoreGuard(r *web.Request, next web.Next) *web.Response {
	// 导入期间会重建会话表，轮询也必须在认证查询前暂停。
	if r.Method != "OPTIONS" && r.URL.Path != "/up" {
		busy, err := cache.Has(r, services.TempRestoring)
		if err != nil {
			return web.Fail(err)
		}
		if busy {
			return web.JSON(map[string]any{"code": 503, "message": "数据库恢复中，请稍后再试"}).WithStatus(503).WithHeader("Retry-After", "5")
		}
	}
	return next(r)
}

func dispatchDue(ctx context.Context) error {
	if busy, err := cache.Has(ctx, services.TempRestoring); err != nil || busy {
		return err
	}
	now := date.Now(ctx).Unix()
	tasks, err := model.Query[models.AdminTask]().WhereEq("enabled", true).Where("next_at", "<=", now).Get(ctx)
	if err != nil {
		return err
	}
	var problems []error
	for _, t := range tasks {
		err := claim(ctx, "admin_tasks", t.ID, t.NextAt, t.Cron, t.Timezone, func() error {
			_, err := queue.Dispatch(ctx, jobs.RunTask{ID: t.ID})
			return err
		})
		if err != nil {
			problems = append(problems, err)
		}
	}
	plans, err := model.Query[models.AdminBackupPlan]().WhereEq("enabled", true).Where("next_at", "<=", now).Get(ctx)
	if err != nil {
		return errors.Join(err, errors.Join(problems...))
	}
	for _, p := range plans {
		err := claim(ctx, "admin_backup_plans", p.ID, p.NextAt, services.DailyCron(p.Time), p.Timezone, func() error {
			_, err := jobs.StartBackup(ctx, p, 0)
			return err
		})
		if err != nil {
			problems = append(problems, err)
		}
	}
	return errors.Join(errors.Join(problems...), services.QueueAlerts(ctx))
}

// Only one runner can advance a given window, including after a restart.
func claim(ctx context.Context, table string, id, at int64, cron, zone string, dispatch func() error) error {
	next, err := services.NextRun(ctx, cron, zone, true)
	if err != nil {
		return err
	}
	row := db.Table(table).WhereEq("id", id).WhereEq("enabled", true)
	n, err := row.WhereEq("next_at", at).Update(ctx, db.Values{"next_at": next})
	if err != nil || n == 0 {
		return err
	}
	if err := dispatch(); err != nil {
		_, undo := row.WhereEq("next_at", next).Update(ctx, db.Values{"next_at": at})
		return errors.Join(err, undo)
	}
	return nil
}

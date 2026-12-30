package commands

import (
	"context"
	"errors"

	laravel "go.laravel.com"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/schedule"

	"github.com/dawnim/laravel-go-server/jobs"
	"github.com/dawnim/laravel-go-server/services"
)

func RegisterOperations(r *laravel.Registrar) {
	env := r.Env()
	ops := &services.Operations{Hosts: env.List("ADMIN_TASK_HOSTS")}
	r.Services(ops)
	r.Jobs(jobs.RunTask{})
	retention := env.Int("ADMIN_LOG_RETENTION_DAYS")
	r.Schedule(func(_ context.Context, s *schedule.Schedule) {
		ops.Schedule = s
		s.Call("admin:tasks", dispatchDue).EveryMinute().OnOneRunner()
		s.Call("admin:security", services.ScanSecurity).EveryMinute().WithoutOverlapping().OnOneRunner()
		if retention > 0 {
			s.Call("admin:prune-logs", func(ctx context.Context) error {
				before := date.Now(ctx).UTC().AddDate(0, 0, -retention).Unix()
				for _, table := range []string{"admin_login_logs", "admin_operation_logs", "admin_mail_logs", "admin_task_logs"} {
					q := db.Table(table).WhereLt("created_at", before)
					if table == "admin_task_logs" {
						q = q.WhereNotIn("status", []string{"waiting", "running"})
					}
					if _, err := services.DeleteLogBatches(ctx, q, nil); err != nil {
						return err
					}
				}
				return nil
			}).DailyAt("03:00").WithoutOverlapping().OnOneRunner()
		}
	})
}

func dispatchDue(ctx context.Context) error {
	if err := jobs.ExpireTaskRuns(ctx); err != nil {
		return err
	}
	ids, err := db.Table("admin_tasks").WhereEq("enabled", true).WhereLe("next_at", date.Now(ctx).Unix()).Pluck[int64](db.Writer(ctx), "id")
	if err != nil {
		return err
	}
	var problems []error
	for _, id := range ids {
		if _, err := jobs.DispatchTask(ctx, id, false); err != nil {
			problems = append(problems, err)
		}
	}
	return errors.Join(append(problems, services.QueueAlerts(ctx))...)
}

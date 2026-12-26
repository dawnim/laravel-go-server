package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

type RunBackup struct {
	ID      string `json:"id"`
	Token   string `json:"token"`
	Restore bool   `json:"restore"`
}

func (RunBackup) JobOptions() queue.Options {
	return queue.Options{Tries: 1, Timeout: time.Hour}
}

func StartBackup(ctx context.Context, plan models.AdminBackupPlan, operator int64) (services.Backup, error) {
	b, err := services.NewBackup(ctx, plan, operator)
	if err != nil {
		return services.Backup{}, err
	}
	return enqueue(ctx, b, false)
}

func StartRestore(ctx context.Context, id string, operator int64) (services.Backup, error) {
	var result services.Backup
	lock := cache.Lock(fmt.Sprintf(services.LockTask, "restore:"+id), time.Minute)
	err := lock.BlockRun(ctx, 0, func(ctx context.Context) error {
		b, err := services.FindBackup(ctx, id)
		if err != nil {
			return err
		}
		if err := b.QueueRestore(ctx, operator); err != nil {
			return err
		}
		result, err = enqueue(ctx, b, true)
		return err
	})
	return result, err
}

func enqueue(ctx context.Context, b services.Manifest, restore bool) (services.Backup, error) {
	_, err := queue.OnQueue(services.DatabaseQueue(config.From(ctx), b.Connection)).Dispatch(ctx, RunBackup{ID: b.ID, Token: b.Token, Restore: restore})
	q := config.From(ctx).Queue
	if q.Connections[q.Default].Driver == "sync" {
		current, readErr := services.FindBackup(ctx, b.ID)
		return current.Backup, errors.Join(err, readErr)
	}
	if err != nil {
		return b.Backup, b.Finish(ctx, restore, errors.New("任务入队失败"))
	}
	return b.Backup, nil
}

func (j RunBackup) Handle(ctx context.Context) error {
	b, err := services.FindBackup(ctx, j.ID)
	if err != nil {
		return err
	}
	if b.Token != j.Token {
		return nil
	}
	if j.Restore && b.RestoreStatus != "queued" || !j.Restore && b.Status != "queued" {
		return nil
	}
	lock := services.DatabaseLock(b.Connection)
	granted, err := lock.Run(ctx, func(ctx context.Context) error {
		current, err := services.FindBackup(ctx, j.ID)
		if err != nil {
			return err
		}
		if current.Token != j.Token || j.Restore && current.RestoreStatus != "queued" || !j.Restore && current.Status != "queued" {
			return nil
		}
		return current.Execute(ctx, j.Restore)
	})
	if !granted && err == nil {
		return b.Finish(ctx, j.Restore, web.Errorf(409, "当前数据库正在备份、恢复或同步结构"))
	}
	return err
}

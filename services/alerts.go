package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/db"
)

// All messages are built from internal identifiers and counts. Provider
// errors, request parameters, job payloads and backup contents stay private.
func incident(ctx context.Context, key, title, path, problem string) {
	var changed bool
	var err error
	if problem != "" {
		changed, err = cache.Add(ctx, TempAlert+key, true, 7*24*time.Hour)
	} else {
		_, changed, err = cache.Pull[bool](ctx, TempAlert+key)
		problem = "异常已解除。"
		title += "已恢复"
	}
	if err != nil {
		slog.WarnContext(ctx, "未能更新告警状态", "incident", key)
		return
	}
	if !changed {
		return
	}
	ids, err := db.Table("admin_users").WhereEq("super_admin", true).WhereEq("status", 1).Pluck[int64](ctx, "id")
	if err != nil {
		slog.WarnContext(ctx, "未能读取告警接收人", "incident", key)
		return
	}
	for _, id := range ids {
		if err := Notify(ctx, id, title, problem, path); err != nil {
			slog.WarnContext(ctx, "告警通知未送达", "incident", key, "user_id", id)
		}
	}
}

func TaskAlert(ctx context.Context, id int64, failed bool) {
	var problem string
	if failed {
		recent, err := db.Table("admin_task_logs").WhereEq("task_id", id).
			OrderByDesc("created_at").OrderByDesc("id").Limit(3).Pluck[string](ctx, "status")
		if err != nil || len(recent) < 3 {
			return
		}
		for _, status := range recent {
			if status != "failed" {
				return
			}
		}
		problem = "连续三次执行失败，请查看最近执行记录。"
	}
	incident(ctx, fmt.Sprintf("task:%d", id), fmt.Sprintf("定时任务 #%d", id), "/tools/tasks", problem)
}

func (b Manifest) alert(ctx context.Context, restore, failed bool) {
	action := "备份"
	if restore {
		action = "恢复"
	}
	var problem string
	if failed {
		problem = action + "失败，请查看备份记录并核对数据库状态。"
	}
	incident(ctx, fmt.Sprintf("backup:%d:%t", b.PlanID, restore), fmt.Sprintf("数据库%s #%d", action, b.PlanID), "/monitor/backups", problem)
}

type queueSample struct {
	Pending    int64 `json:"pending"`
	Unattended bool  `json:"unattended"`
	Growth     int   `json:"growth"`
}

// QueueAlerts runs from schedule:work, so it can report a queue even when
// none of that queue's workers are online.
func QueueAlerts(ctx context.Context) error {
	queues := config.From(ctx).Queue
	if queues.Connections[queues.Default].Driver != "redis" {
		return nil
	}
	pool := laravel.ServicesOf[*WorkerPool](ctx)
	workers, err := Workers(ctx)
	if err != nil {
		return err
	}
	failures := map[string]int{}
	if pool.Metrics {
		metrics, err := QueueMetrics(ctx, 5)
		if err != nil {
			return err
		}
		for _, m := range metrics {
			failures[m.Connection+":"+m.Queue] += m.Failed
		}
	}
	var problems []error
	for _, q := range pool.Queues {
		depth, err := q.Depth(ctx)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if !depth.Available || depth.Paused {
			continue
		}
		online := 0
		for _, w := range workers {
			if w.Online && w.Works(q) {
				online++
			}
		}
		if err := q.alert(ctx, depth.Pending, online, failures[q.Key()]); err != nil {
			problems = append(problems, err)
		}
	}
	return errors.Join(problems...)
}

func (q WorkerQueue) alert(ctx context.Context, pending int64, online, failed int) error {
	key := TempQueueSample + q.Key()
	previous, _, err := cache.Get[queueSample](ctx, key)
	if err != nil {
		return err
	}
	sample := queueSample{Pending: pending, Unattended: online == 0 && pending > 0}
	if previous.Pending > 0 && pending > previous.Pending {
		sample.Growth = previous.Growth + 1
	}
	if err := cache.Put(ctx, key, sample, 3*time.Minute); err != nil {
		return err
	}

	var problem string
	switch {
	case q.Group == "serial" && online > 1:
		problem = fmt.Sprintf("有 %d 个串行消费者在线，请核查进程归属。", online)
	case sample.Unattended && previous.Unattended:
		problem = fmt.Sprintf("连续两次检查均无消费者，当前等待 %d 个任务。", pending)
	case sample.Growth >= 2:
		problem = fmt.Sprintf("等待任务连续增长，当前积压 %d 个。", pending)
	}
	name := "队列 " + q.Key()
	incident(ctx, "queue:"+q.Key(), name, "/monitor/queues", problem)
	problem = ""
	if failed > 0 {
		problem = fmt.Sprintf("最近五分钟内有 %d 个任务永久失败。", failed)
	}
	incident(ctx, "failure:"+q.Key(), name+" 任务失败", "/monitor/queues", problem)
	return nil
}

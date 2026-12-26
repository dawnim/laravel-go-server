package queuefailures

import (
	"cmp"
	"context"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/services"
)

type filters struct {
	Minutes int    `json:"minutes"`
	Queue   string `json:"queue"`
	PerPage int    `json:"per_page"`
}

type failure struct {
	Retryable  bool   `json:"retryable"`
	Reason     string `json:"reason"`
	JobID      string `json:"job_id"`
	Queue      string `json:"queue"`
	Name       string `json:"name"`
	Connection string `json:"connection"`
	FailedAt   int64  `json:"failed_at"`
}

// Queue errors may include payloads, URLs, credentials or stack traces.
// Forward only fixed diagnostics. All other errors stay server-side.
func diagnostic(message string) string {
	switch message {
	case "域名解析失败", "请求超时", "TLS 证书验证失败", "仅支持公网请求", "目标域名未获准访问", "请求失败，请检查地址、网络、证书或超时时间", "地址格式无效", "备份清单校验失败", "已有恢复任务正在运行", "备份文件校验失败，未执行恢复", "context deadline exceeded":
		return message
	}
	if code, ok := strings.CutPrefix(message, "HTTP "); ok && len(code) == 3 && strings.Trim(code, "0123456789") == "" {
		return message
	}
	return ""
}

func Index(r *web.Request) *web.Response {
	filter, err := r.Query[filters]()
	if err != nil {
		return web.Fail(err)
	}
	settings := config.From(r).Queue.Failed
	page := r.Page(min(max(cmp.Or(filter.PerPage, 20), 1), 100))
	if settings.Discard {
		return handlers.OK(handlers.Page[failure]{Page: page.Number, PerPage: page.Size})
	}
	ctx := context.Context(r)
	if settings.Connection != "" {
		ctx = db.Connection(ctx, settings.Connection)
	}
	q := db.Table(settings.Table).Select("job_id", "queue", "connection", "payload", "error", "failed_at")
	if filter.Queue != "" {
		q = q.WhereEq("queue", filter.Queue)
	}

	if filter.Minutes > 0 {
		start := date.Now(ctx).Truncate(time.Minute).Add(-time.Duration(min(filter.Minutes, 1440)-1) * time.Minute)
		q = q.Where("failed_at", ">=", start)
	}
	type row struct {
		JobID, Queue, Connection, Payload, Error string
		FailedAt                                 time.Time
	}
	rows, err := q.OrderByDesc("failed_at").OrderByDesc("id").Paginate[row](ctx, page)
	if err != nil {
		return web.Fail(err)
	}
	items := rows.Map(func(f row) failure {
		job := queue.FailedJob{Payload: []byte(f.Payload)}

		name := job.Name()
		return failure{Retryable: retryable(name), Reason: diagnostic(f.Error), JobID: f.JobID, Name: name, Connection: f.Connection, Queue: f.Queue, FailedAt: f.FailedAt.Unix()}
	})

	return handlers.OK(handlers.Page[failure]{
		Items: items.Items(), Total: rows.Total(), Page: rows.CurrentPage(), PerPage: rows.PerPage(),
	})
}

// State-bound jobs need a fresh domain operation, not a replay of the old token.
func retryable(name string) bool {
	switch name {
	case "", "github.com/dawnim/laravel-go-server/jobs.RunBackup", "github.com/dawnim/laravel-go-server/jobs.ProcessTransfer":
		return false
	}
	return true
}

func Retry(r *web.Request) *web.Response   { return change(r, "retry") }
func Destroy(r *web.Request) *web.Response { return change(r, "destroy") }

func change(r *web.Request, action string) *web.Response {
	id := queue.JobID(r.PathValue("id"))
	q := queue.From(r)
	failed := q.Failed()
	if failed == nil {
		return handlers.Error(404, "未启用失败记录")
	}
	err := cache.Lock(services.LockFailedJob+string(id), time.Minute).BlockRun(r, 0, func(ctx context.Context) error {
		job, ok, err := failed.Find(ctx, id)
		if err != nil {
			return err
		}
		if !ok {
			return web.Errorf(404, "失败记录不存在")
		}
		if action == "retry" {
			if !retryable(job.Name()) {
				return web.Errorf(422, "请在原业务页面重新发起任务")
			}
			if err := q.Retry(ctx, job); err != nil {
				return web.Errorf(409, "任务重试失败，请检查原队列和任务状态")
			}
		} else if _, err = failed.Forget(ctx, id); err != nil {
			return err
		}
		return services.Audit(ctx, r, "queues", action, 0, map[string]any{"job_id": id, "queue": job.Queue, "name": job.Name()}, nil)
	})
	return handlers.Result(nil, err)
}

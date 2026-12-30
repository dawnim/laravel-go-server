package queuefailures

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/jobs"
	"github.com/dawnim/laravel-go-server/models"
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
	case "域名解析失败", "请求超时", "TLS 证书验证失败", "仅支持公网请求", "目标域名未获准访问", "请求失败，请检查地址、网络、证书或超时时间", "地址格式无效", "context deadline exceeded":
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
		name := (queue.FailedJob{Payload: []byte(f.Payload)}).Name()
		return failure{Retryable: retryable(ctx, name), Reason: diagnostic(f.Error), JobID: f.JobID, Name: name, Connection: f.Connection, Queue: f.Queue, FailedAt: f.FailedAt.Unix()}
	})

	return handlers.OK(handlers.Page[failure]{
		Items: items.Items(), Total: rows.Total(), Page: rows.CurrentPage(), PerPage: rows.PerPage(),
	})
}

const taskJob = "github.com/dawnim/laravel-go-server/jobs.RunTask"

func retryable(ctx context.Context, name string) bool {
	switch name {
	case taskJob:
		return models.CurrentUser(ctx).Can("admin.tasks.run")
	case "", "github.com/dawnim/laravel-go-server/jobs.ProcessTransfer":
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
		job, ok, err := failed.Find(db.Writer(ctx), id)
		if err != nil {
			return err
		}
		if !ok {
			return web.Errorf(404, "失败记录不存在")
		}
		name := job.Name()
		switch {
		case action == "destroy":
			_, err = failed.Forget(ctx, id)
		case !retryable(ctx, name):
			return web.Errorf(422, "请在原业务页面重新发起任务")
		case name == taskJob:
			// 重试生成新的执行记录，按当前策略排队。
			var payload struct {
				Data jobs.RunTask `json:"data"`
			}
			if err := json.Unmarshal(job.Payload, &payload); err != nil {
				return web.Errorf(422, "任务数据无效")
			}
			run, dispatchErr := jobs.DispatchTask(ctx, payload.Data.ID, true)
			if dispatchErr != nil {
				return dispatchErr
			}
			if run.Status == "skipped" {
				return web.Errorf(409, "上次执行尚未结束")
			}
			_, err = failed.Forget(ctx, id)
		default:
			if err := q.Retry(ctx, job); err != nil {
				return web.Errorf(409, "任务重试失败，请检查原队列和任务状态")
			}
		}
		if err != nil {
			return err
		}
		return services.Audit(ctx, r, "queues", action, 0, map[string]any{"job_id": id, "queue": job.Queue, "name": name}, nil)
	})
	return handlers.Result(nil, err)
}

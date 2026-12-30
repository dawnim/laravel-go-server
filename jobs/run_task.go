package jobs

import (
	"context"
	"crypto/tls"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

const taskWait = 24 * time.Hour

type RunTask struct {
	ID     int64 `json:"id"`
	LogID  int64 `json:"log_id"`
	Manual bool  `json:"manual"`
	Queued bool  `json:"queued"`
}

func activeRuns(id int64) *db.Query {
	return db.Table("admin_task_logs").WhereEq("task_id", id).WhereIn("status", []string{"waiting", "running"})
}

// DispatchTask 在同一行锁下推进调度时间、登记执行顺序，提交后再入队。
func DispatchTask(ctx context.Context, id int64, manual bool) (models.AdminTaskLog, error) {
	var run models.AdminTaskLog
	var due, next int64
	row := db.Table("admin_tasks").WhereEq("id", id)
	job := RunTask{ID: id, Manual: manual}
	err := db.Transaction(ctx, func(ctx context.Context) error {
		task, err := row.Select("name", "overlap", "enabled", "next_at", "cron", "timezone").LockForUpdate().First[models.AdminTask](ctx)
		if err != nil {
			return err
		}
		now := date.Now(ctx).Unix()
		if !manual {
			if !task.Enabled || task.NextAt > now {
				return nil
			}
			due = task.NextAt
			next, err = services.NextRun(ctx, task.Cron, task.Timezone, true)
			if err != nil {
				return err
			}
			if _, err := row.Update(ctx, db.Values{"next_at": next}); err != nil {
				return err
			}
		}
		run = models.AdminTaskLog{TaskID: id, Name: task.Name, Status: "waiting", CreatedAt: now}
		job.Queued = task.Overlap == "queue"
		if task.Overlap == "skip" {
			busy, err := activeRuns(id).Exists(ctx)
			if err != nil {
				return err
			}
			if busy {
				run.Status, run.Error = "skipped", "上次执行尚未结束"
			}
		}
		return model.Create(ctx, &run)
	})
	if err != nil || run.Status != "waiting" {
		return run, err
	}
	job.LogID = run.ID
	_, err = queue.Dispatch(ctx, job)
	if err == nil {
		return run, nil
	}

	// 只有尚未开始的任务才能退回调度时间，避免同步请求失败后重复执行。
	ctx = context.WithoutCancel(ctx)
	n, saveErr := db.Table("admin_task_logs").WhereEq("id", run.ID).WhereEq("status", "waiting").
		Update(ctx, db.Values{"status": "failed", "error": "任务入队失败"})
	if n > 0 && !manual {
		_, saveErr = row.WhereEq("next_at", next).Update(ctx, db.Values{"next_at": due})
	}
	return run, errors.Join(err, saveErr)
}

func (RunTask) JobOptions() queue.Options {
	return queue.Options{Queue: "parallel", RetryFor: taskWait, MaxErrors: 1, Timeout: 2 * time.Minute}
}

func (j RunTask) Handle(ctx context.Context) error {
	ctx = db.Writer(ctx)
	row := db.Table("admin_task_logs").WhereEq("task_id", j.ID).WhereEq("id", j.LogID)
	task, err := model.Find[models.AdminTask](ctx, j.ID)
	if err != nil && !db.IsNotFound(err) {
		return err
	}
	if err != nil || !task.Enabled && !j.Manual {
		if _, err := row.WhereEq("status", "waiting").Update(ctx, db.Values{"status": "skipped", "error": "任务已停用或删除"}); err != nil {
			return err
		}
		return queue.Delete()
	}
	if j.Queued {
		ahead, err := activeRuns(j.ID).WhereLt("id", j.LogID).Exists(ctx)
		if err != nil {
			return err
		}
		if ahead {
			if !queue.From(ctx).Delays("") {
				return errors.New("排队等待需要异步队列")
			}
			return queue.Release(time.Second)
		}
	}
	n, err := row.WhereEq("status", "waiting").Update(ctx, db.Values{"status": "running", "started_at": date.Now(ctx).Unix()})
	if err != nil {
		return err
	}
	if n == 0 {
		return queue.Delete()
	}

	start := time.Now()
	var code int
	if err = services.ValidateTask(ctx, &task); err == nil {
		code, err = runRequests(ctx, task, services.PublicClient(time.Duration(task.Timeout)*time.Second))
	}
	result := db.Values{"code": code, "duration_ms": time.Since(start).Milliseconds(), "status": "success"}
	if err != nil {
		result["status"], result["error"] = "failed", err.Error()
	}
	if _, saveErr := row.Update(ctx, result); saveErr != nil {
		return errors.Join(err, saveErr)
	}
	services.TaskAlert(ctx, task.ID, err != nil)
	return err
}

func (j RunTask) Failed(ctx context.Context, _ error) error {
	_, err := activeRuns(j.ID).WhereEq("id", j.LogID).Update(ctx, db.Values{"status": "failed", "error": "任务未能正常执行"})
	return err
}

// 进程被强制终止或队列丢失时，不能让一条记录永久挡住后续触发。
func ExpireTaskRuns(ctx context.Context) error {
	now := date.Now(ctx)
	runs := db.Table("admin_task_logs")
	_, err := runs.WhereEq("status", "running").WhereLt("started_at", now.Add(-3*time.Minute).Unix()).
		Update(ctx, db.Values{"status": "failed", "error": "任务执行中断"})
	if err != nil {
		return err
	}
	_, err = runs.WhereEq("status", "waiting").WhereLt("created_at", now.Add(-taskWait).Unix()).
		Update(ctx, db.Values{"status": "failed", "error": "任务等待超时"})
	return err
}

func runRequests(ctx context.Context, task models.AdminTask, client *http.Client) (int, error) {
	for attempt := 0; ; attempt++ {
		code, err := request(ctx, task, client)
		if err == nil || attempt >= task.Retries || ctx.Err() != nil {
			return code, err
		}
	}
}

func request(ctx context.Context, task models.AdminTask, client *http.Client) (int, error) {
	method := task.Method
	if method == "MONITOR" {
		method = http.MethodGet
	}
	var body io.Reader
	if method == http.MethodPost {
		body = strings.NewReader(task.Params)
	} else {
		target, _ := url.Parse(task.URL)
		query := target.Query()
		var params map[string]any
		if err := json.Unmarshal([]byte(task.Params), &params); err != nil {
			return 0, err
		}
		for k, v := range params {
			query.Set(k, fmt.Sprint(v))
		}
		target.RawQuery = query.Encode()
		task.URL = target.String()
	}
	req, err := http.NewRequestWithContext(ctx, method, task.URL, body)
	if err != nil {
		return 0, errors.New("地址格式无效")
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := client.Do(req)
	if err != nil {
		var certificate *tls.CertificateVerificationError
		var dns *net.DNSError
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			return 0, errors.New("请求超时")
		case errors.As(err, &certificate):
			return 0, errors.New("TLS 证书验证失败")
		case errors.As(err, &dns):
			return 0, errors.New("域名解析失败")
		default:
			return 0, errors.New("请求失败，请检查地址、网络、证书或超时时间")
		}
	}
	response.Body.Close()
	if task.Method == "MONITOR" && response.StatusCode != 0 && response.StatusCode/100 != 5 {
		return response.StatusCode, nil
	}
	if response.StatusCode/100 != 2 {
		return response.StatusCode, fmt.Errorf("HTTP %d", response.StatusCode)
	}
	return response.StatusCode, nil
}

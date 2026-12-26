package services

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/model"
	"go.laravel.com/schedule"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/models"
)

type Operations struct {
	Application func() laravel.Options
	Schedule    *schedule.Schedule
	Disks       []string
	Hosts       []string
	Version     string
}

type TaskInfo struct {
	models.AdminTask
	Source string `json:"source"`
	Repeat int    `json:"repeat"`
}

// TaskSummary keeps request bodies and URL tokens out of lists and audit logs.
func TaskSummary(task models.AdminTask) models.AdminTask {
	target, err := url.Parse(task.URL)
	task.URL, task.Params = "", ""
	if err == nil && target.Host != "" {
		task.URL = target.Scheme + "://" + target.Host
	}
	return task
}

func Tasks(ctx context.Context) ([]TaskInfo, error) {
	ops := laravel.ServicesOf[*Operations](ctx)
	entries, err := ops.Schedule.List(ctx, date.Now(ctx))
	if err != nil {
		return nil, err
	}
	items := make([]TaskInfo, 0, len(entries))
	for _, task := range entries {
		row := TaskInfo{Source: "business", Repeat: int(task.Repeat / time.Second)}
		if strings.HasPrefix(task.Name, "admin:") {
			row.Source = "system"
		}
		row.Name, row.Cron, row.Timezone = task.Name, task.Expression, "UTC"
		row.Enabled = len(task.Environments) == 0 || slices.Contains(task.Environments, string(config.From(ctx).App.Env))
		if row.Enabled && !task.Next.IsZero() {
			row.NextAt = task.Next.Unix()
		}
		items = append(items, row)
	}
	online, err := model.Query[models.AdminTask]().OrderByDesc("id").Get(ctx)
	if err != nil {
		return nil, err
	}
	for _, item := range online {
		items = append(items, TaskInfo{AdminTask: TaskSummary(item), Source: "online"})
	}
	plans, err := model.Query[models.AdminBackupPlan]().OrderByDesc("id").Get(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range plans {
		items = append(items, TaskInfo{Source: "backup", AdminTask: models.AdminTask{ID: p.ID, Name: p.Name, Timezone: p.Timezone, Cron: DailyCron(p.Time), NextAt: p.NextAt, Enabled: p.Enabled}})
	}
	return items, nil
}

func DailyCron(at string) string {
	t, err := time.Parse("15:04", at)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d %d * * *", t.Minute(), t.Hour())
}

// Laravel Go cron uses UTC. Project wall time onto that calendar, then resolve
// the next matching wall time in the plan's zone, skipping DST gaps.
func NextRun(ctx context.Context, expression, zone string, enabled bool) (int64, error) {
	loc, err := time.LoadLocation(zone)
	if err != nil || zone == "" || zone == "Local" {
		return 0, web.Errorf(422, "时区无效")
	}
	clock := schedule.New(schedule.Config{})
	clock.Call("plan", func(context.Context) error { return nil }).Cron(expression)
	if err := clock.Check(); err != nil {
		return 0, web.Errorf(422, "Cron 表达式无效")
	}
	if !enabled {
		return 0, nil
	}
	now := date.Now(ctx).In(loc)
	wall := time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), now.Minute(), now.Second(), 0, time.UTC)
	for {
		entries, err := clock.List(ctx, wall)
		if err != nil {
			return 0, err
		}
		wall = entries[0].Next
		if wall.IsZero() {
			return 0, web.Errorf(422, "此计划没有可执行的时间")
		}
		next := time.Date(wall.Year(), wall.Month(), wall.Day(), wall.Hour(), wall.Minute(), 0, 0, loc)
		if next.Hour() == wall.Hour() && next.Minute() == wall.Minute() && next.After(now) {
			return next.Unix(), nil
		}
	}
}

func ValidateTask(ctx context.Context, task *models.AdminTask) error {
	if task.Name == "" || !slices.Contains([]string{"GET", "POST", "MONITOR"}, task.Method) {
		return web.Errorf(422, "请输入名称并选择请求类型")
	}
	if task.Timeout < 1 || task.Timeout > 30 || task.Retries < 0 || task.Retries > 2 {
		return web.Errorf(422, "超时须为 1 至 30 秒，重试须为 0 至 2 次")
	}
	target, err := PublicURL(task.URL)
	if err != nil {
		return err
	}
	hosts := laravel.ServicesOf[*Operations](ctx).Hosts
	if len(hosts) > 0 && !slices.Contains(hosts, strings.ToLower(target.Hostname())) {
		return web.Errorf(422, "目标域名未获准访问")
	}
	if task.Params == "" {
		task.Params = "{}"
	}
	var params map[string]any
	if len(task.Params) > 65536 || json.Unmarshal([]byte(task.Params), &params) != nil || params == nil {
		return web.Errorf(422, "参数应为 JSON 对象，最大 64 KB")
	}
	if task.Method != http.MethodPost {
		for _, v := range params {
			switch v.(type) {
			case string, float64, bool:
			default:
				return web.Errorf(422, "查询参数仅支持文本、数字和布尔值")
			}
		}
	}
	return nil
}

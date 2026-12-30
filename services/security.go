package services

import (
	"cmp"
	"context"
	"fmt"
	"net/mail"
	"regexp"
	"slices"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/support/geoip"
)

const SecurityKey = "_security"
const auditWindow = 300 // 每五分钟按规则和对象合并，同一窗口只提醒一次。

type SecurityRule struct {
	Key       string `json:"key"`
	Title     string `json:"title"`
	Level     string `json:"level"`
	Enabled   bool   `json:"enabled"`
	Threshold int    `json:"threshold"`
}

type SecurityConfig struct {
	Rules  []SecurityRule `json:"rules"`
	Email  string         `json:"email"`
	WeCom  string         `json:"wecom"`
	Feishu string         `json:"feishu"`
}

func SecuritySettings(ctx context.Context) (SecurityConfig, error) {
	row, err := db.Table("admin_settings").WhereEq("key", SecurityKey).Value[db.JSON[SecurityConfig]](ctx, "val")
	if !db.IsNotFound(err) {
		return row.V, err
	}
	return SecurityConfig{Rules: []SecurityRule{
		{"login_ip", "同一 IP 登录失败", "high", true, 5},
		{"login_account", "同一账号登录失败", "high", true, 5},
		{"login_region", "登录地区变化", "warning", true, 1},
		{"privilege", "权限变更", "high", true, 1},
		{"settings", "系统配置变更", "warning", true, 1},
		{"deletion", "批量删除", "high", true, 10},
		{"export", "批量导出", "warning", true, 1000},
		{"prune", "清理审计日志", "high", true, 1},
	}}, nil
}

func (c *SecurityConfig) ApplyRules(input []SecurityRule) error {
	for _, v := range input {
		i := slices.IndexFunc(c.Rules, func(r SecurityRule) bool { return r.Key == v.Key })
		if i < 0 || v.Threshold < 1 || v.Threshold > 10000000 {
			return web.Errorf(422, "请检查审计规则和阈值")
		}
		c.Rules[i].Enabled = v.Enabled
		c.Rules[i].Threshold = v.Threshold
	}
	return nil
}

var weComHook = regexp.MustCompile(`^https://qyapi\.weixin\.qq\.com/cgi-bin/webhook/send\?key=[a-zA-Z0-9_-]{8,128}$`)
var feishuHook = regexp.MustCompile(`^https://open\.feishu\.cn/open-apis/bot/v2/hook/[a-zA-Z0-9_-]{8,128}$`)

func (c SecurityConfig) Validate() error {
	if c.Email != "" {
		if a, err := mail.ParseAddress(c.Email); err != nil || a.Address != c.Email || len(c.Email) > 254 {
			return web.Errorf(422, "请输入有效邮箱")
		}
	}
	if c.WeCom != "" && !weComHook.MatchString(c.WeCom) {
		return web.Errorf(422, "请填写有效的企业微信机器人地址")
	}
	if c.Feishu != "" && !feishuHook.MatchString(c.Feishu) {
		return web.Errorf(422, "请填写有效的飞书机器人地址")
	}
	return nil
}

// Evaluate reads the same logs for both the scheduler and historical previews.
func (c SecurityConfig) Evaluate(ctx context.Context, from, until int64) ([]models.AdminAlert, error) {
	rules := map[string]SecurityRule{}
	for _, rule := range c.Rules {
		if rule.Enabled {
			rules[rule.Key] = rule
		}
	}
	type group struct {
		rule, subject string
		start         int64
	}
	groups := map[group]*models.AdminAlert{}
	add := func(key, subject string, at, id int64, n int) {
		rule, ok := rules[key]
		if !ok || subject == "" || n <= 0 {
			return
		}
		k := group{key, subject, at - at%auditWindow}
		a := groups[k]
		if a == nil {
			a = &models.AdminAlert{Rule: key, Subject: subject, Summary: rule.Title, Level: rule.Level, StartedAt: k.start, Status: 1}
			groups[k] = a
		}
		a.Hits += n
		if len(a.Evidence.V) < 20 {
			a.Evidence.V = append(a.Evidence.V, id)
		}
		if a.CreatedAt == 0 && a.Hits >= rule.Threshold {
			a.CreatedAt = at
		}
	}

	last := map[int64]string{}
	logins := db.Table("admin_login_logs").WhereGe("created_at", from).WhereLt("created_at", until).
		Select("id", "username", "ip", "user_id", "status", "created_at")
	for item, err := range logins.LazyByID[models.AdminLoginLog](ctx, 500, "id") {
		if err != nil {
			return nil, err
		}
		if item.Status != 1 {
			add("login_ip", item.IP, item.CreatedAt, item.ID, 1)
			add("login_account", strings.ToLower(item.Username), item.CreatedAt, item.ID, 1)
			continue
		}
		if !rules["login_region"].Enabled {
			continue
		}
		region := geoip.Region(ctx, item.IP)
		if region == "" {
			continue
		}
		prior, ok := last[item.UserID]
		if !ok {
			ip, err := db.Table("admin_login_logs").WhereEq("user_id", item.UserID).WhereEq("status", 1).WhereLt("created_at", from).OrderByDesc("created_at").OrderByDesc("id").Value[string](ctx, "ip")
			if err != nil && !db.IsNotFound(err) {
				return nil, err
			}
			prior = geoip.Region(ctx, ip)
		}
		if prior != "" && prior != region {
			add("login_region", item.Username, item.CreatedAt, item.ID, 1)
		}
		last[item.UserID] = region
	}

	ops := db.Table("admin_operation_logs").WhereGe("created_at", from).WhereLt("created_at", until).
		WhereGroup(func(q *db.Query) *db.Query {
			return q.WhereIn("action", []string{"destroy", "export"}).OrWhereGroup(func(q *db.Query) *db.Query {
				return q.WhereIn("resource", []string{"users", "roles", "menus", "settings", "setting-groups", "alerts"}).WhereIn("action", []string{"store", "update", "update_options", "rules"})
			})
		}).Select("id", "username", "action", "resource", "resource_id", "created_at", "after")
	for op, err := range ops.LazyByID[models.AdminOperationLog](ctx, 300, "id") {
		if err != nil {
			return nil, err
		}
		after, _ := op.After.V.(map[string]any)
		switch {
		case op.Action == "export":
			count, _ := after["count"].(float64)
			add("export", op.Username, op.CreatedAt, op.ID, int(count))
		case op.Resource == "roles" || op.Resource == "menus" || op.Resource == "users" && after["role_ids"] != nil:
			add("privilege", op.Username, op.CreatedAt, op.ID, 1)
		case op.Resource == "settings" || op.Resource == "setting-groups" || op.Resource == "alerts" && op.Action == "rules":
			add("settings", op.Username, op.CreatedAt, op.ID, 1)
		case op.Action == "destroy" && strings.HasSuffix(op.Resource, "-logs"):
			add("prune", op.Username, op.CreatedAt, op.ID, 1)
		}
		if op.Action == "destroy" && op.ResourceID > 0 {
			add("deletion", op.Username, op.CreatedAt, op.ID, 1)
		}
	}
	items := []models.AdminAlert{}
	for _, a := range groups {
		if a.Hits >= rules[a.Rule].Threshold {
			items = append(items, *a)
		}
	}
	slices.SortFunc(items, func(a, b models.AdminAlert) int {
		return cmp.Or(cmp.Compare(b.CreatedAt, a.CreatedAt), cmp.Compare(a.Rule, b.Rule), cmp.Compare(a.Subject, b.Subject))
	})
	return items, nil
}

func ScanSecurity(ctx context.Context) error {
	cfg, err := SecuritySettings(ctx)
	if err != nil {
		return err
	}
	now := date.Now(ctx).Unix()
	items, err := cfg.Evaluate(ctx, now-now%auditWindow-auditWindow, now+1)
	if err != nil {
		return err
	}
	var count, high int
	byRule := make(map[string]int)
	for _, a := range items {
		q := db.Table("admin_alerts")
		n, err := q.InsertOrIgnore(ctx, db.Values{
			"rule": a.Rule, "subject": a.Subject, "summary": a.Summary, "level": a.Level,
			"started_at": a.StartedAt, "created_at": a.CreatedAt, "status": a.Status,
			"hits": a.Hits, "evidence": a.Evidence,
		})
		if err != nil {
			return err
		}
		if n == 0 {
			_, err = q.WhereEq("rule", a.Rule).WhereEq("subject", a.Subject).
				WhereEq("started_at", a.StartedAt).WhereLt("hits", a.Hits).
				Update(ctx, db.Values{"hits": a.Hits, "evidence": a.Evidence})
			if err != nil {
				return err
			}
			continue
		}
		count++
		byRule[a.Rule]++
		if a.Level == "high" {
			high++
		}
	}
	if count > 0 {
		title := "安全审计"
		body := fmt.Sprintf("新增 %d 条安全告警，其中 %d 条高风险。请前往安全审计查看。", count, high)
		notifyAdmins(ctx, "security", title, "/monitor/alerts", body)
		lines := []string{"系统通知"}
		for _, rule := range cfg.Rules {
			if n := byRule[rule.Key]; n > 0 {
				line := fmt.Sprintf("%s %d 条", rule.Title, n)
				if rule.Level == "high" {
					line = "🔴 " + line
				}
				lines = append(lines, line)
			}
		}
		notifyTelegram(ctx, "security", strings.Join(lines, "\n"), nil)
		cfg.send(ctx, title, body)
	}
	return nil
}

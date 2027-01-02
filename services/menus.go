package services

import (
	"cmp"
	"context"
	"slices"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/model"

	"github.com/dawnim/laravel-go-server/models"
)

type Navigation struct {
	Business   []models.AdminMenu
	FieldReads map[string]string
}

func SystemMenus() []models.AdminMenu {
	return []models.AdminMenu{
		{Key: "admin.overview", Title: "控制面板", Path: "/overview", Icon: "ri:pie-chart-line", Type: "directory"},
		{Key: "admin.dashboard", Title: "工作概览", Path: "/dashboard", Icon: "ri:dashboard-line", Type: "page", ParentKey: "admin.overview"},
		{Key: "admin.system", Title: "系统管理", Path: "/system", Icon: "ri:settings-3-line", Type: "directory"},
		{Key: "admin.users", Title: "后台账号", Path: "/system/users", Icon: "ri:user-settings-line", Type: "page", ParentKey: "admin.system"},
		{Key: "admin.roles", Title: "角色管理", Path: "/system/roles", Icon: "ri:shield-user-line", Type: "page", ParentKey: "admin.system"},
		{Key: "admin.departments", Title: "部门管理", Path: "/system/departments", Icon: "ri:organization-chart", Type: "page", ParentKey: "admin.system"},
		{Key: "admin.positions", Transfers: true, Title: "岗位管理", Path: "/system/positions", Icon: "ri:briefcase-line", Type: "page", ParentKey: "admin.system"},
		{Key: "admin.menus", Title: "菜单管理", Path: "/system/menus", Icon: "ri:menu-line", Type: "page", ParentKey: "admin.system"},
		{Key: "admin.attachments", Title: "附件管理", Path: "/system/attachments", Icon: "ri:folder-image-line", Type: "page", ParentKey: "admin.system"},
		{Key: "admin.files", Title: "原始资源", Path: "/system/files", Icon: "ri:hard-drive-3-line", Type: "page", ParentKey: "admin.system"},
		{Key: "admin.settings", Title: "系统设置", Path: "/system/settings", Icon: "ri:settings-4-line", Type: "page", ParentKey: "admin.system"},
		{Key: "admin.artifacts", Title: "任务结果", Path: "/artifacts", Icon: "ri:folder-download-line", Type: "directory"},
		{Key: "admin.exports", Title: "导出数据", Path: "/exports", Icon: "ri:file-download-line", Type: "page", ParentKey: "admin.artifacts"},
		{Key: "admin.monitor", Title: "运维管理", Path: "/monitor", Icon: "ri:computer-line", Type: "directory"},
		{Key: "admin.devices", Title: "设备管理", Path: "/monitor/devices", Icon: "ri:device-line", Type: "page", ParentKey: "admin.monitor"},
		{Key: "admin.service", Title: "服务监控", Path: "/monitor/service", Icon: "ri:server-line", Type: "page", ParentKey: "admin.monitor"},
		{Key: "admin.cache", Title: "缓存管理", Path: "/monitor/cache", Icon: "ri:database-2-line", Type: "page", ParentKey: "admin.monitor"},
		{Key: "admin.database", Title: "库表结构", Path: "/monitor/database", Icon: "ri:table-line", Type: "page", ParentKey: "admin.monitor"},
		{Key: "admin.login-logs", Title: "登录日志", Path: "/monitor/login-logs", Icon: "ri:login-circle-line", Type: "page", ParentKey: "admin.monitor"},
		{Key: "admin.operation-logs", Title: "操作日志", Path: "/monitor/operation-logs", Icon: "ri:file-list-3-line", Type: "page", ParentKey: "admin.monitor"},
		{Key: "admin.mail-logs", Title: "邮件日志", Path: "/monitor/mail-logs", Icon: "ri:mail-line", Type: "page", ParentKey: "admin.monitor"},
		{Key: "admin.queues", Title: "队列监控", Path: "/monitor/queues", Icon: "ri:stack-line", Type: "page", ParentKey: "admin.monitor"},
		{Key: "admin.alerts", Title: "安全审计", Path: "/monitor/alerts", Icon: "ri:shield-check-line", Type: "page", ParentKey: "admin.monitor"},
		{Key: "admin.tools", Title: "开发工具", Path: "/tools", Icon: "ri:tools-line", Type: "directory"},
		{Key: "admin.tasks", Title: "定时任务", Path: "/tools/tasks", Icon: "ri:timer-line", Type: "page", ParentKey: "admin.tools"},
		{Key: "admin.api", Title: "接口文档", Path: "/tools/api", Icon: "ri:braces-line", Type: "page", ParentKey: "admin.tools"},
		{Key: "admin.generator", Title: "代码生成", Path: "/tools/generator", Icon: "ri:code-s-slash-line", Type: "page", ParentKey: "admin.tools"},
	}
}

func codeMenus(ctx context.Context) []models.AdminMenu {
	items := SystemMenus()
	if config.From(ctx).App.Env != config.Local {
		items = slices.DeleteFunc(items, func(item models.AdminMenu) bool { return item.Key == "admin.generator" || item.Key == "admin.api" })
	}
	for i := range items {
		items[i].Status = 1
		items[i].Source = "system"
		items[i].Sort = i * 10
	}
	for _, item := range laravel.ServicesOf[*Navigation](ctx).Business {
		item.Status = 1
		item.Source = "app"
		items = append(items, item)
	}
	return items
}

func Menus(ctx context.Context) ([]models.AdminMenu, error) {
	items := codeMenus(ctx)
	custom, err := model.Query[models.AdminMenu]().OrderBy("id").Get(ctx)
	if err != nil {
		return nil, err
	}
	for i := range custom {
		custom[i].Source = "custom"
	}
	items = append(items, custom...)
	slices.SortStableFunc(items, func(a, b models.AdminMenu) int { return cmp.Compare(a.Sort, b.Sort) })
	return items, nil
}

func MenuTree(items []models.AdminMenu, user *models.AdminUser, all bool) []models.AdminMenu {
	children := map[string][]models.AdminMenu{}
	actions := map[string]Permission{}
	if all {
		for _, group := range Permissions(items) {
			actions[group.Key] = group
		}
	}
	for _, item := range items {
		if !all {
			if item.Status != 1 || item.Type == "button" {
				continue
			}
			if item.Type != "directory" && item.Key != "admin.dashboard" && !user.Can(models.MenuPermission(item.Key, item.Type)) {
				continue
			}
		}
		item.NormalizeDisplay()
		children[item.ParentKey] = append(children[item.ParentKey], item)
	}
	var branch func(string) []models.AdminMenu
	branch = func(key string) []models.AdminMenu {
		list := []models.AdminMenu{}
		for _, item := range children[key] {
			item.Children = branch(item.Key)
			item.FieldPermissions = actions[item.Key].FieldPermissions
			for i, action := range actions[item.Key].Children {
				item.Children = append(item.Children, models.AdminMenu{
					Key: action.Key, ParentKey: item.Key, Title: action.Title, Type: "button",
					Sort: i * 10, Status: item.Status, Source: item.Source, IsKeepAlive: new(false),
				})
			}
			if !all && item.Type == "directory" && len(item.Children) == 0 {
				continue
			}
			list = append(list, item)
		}
		return list
	}
	return branch("")
}

type Permission struct {
	Type             string              `json:"type,omitempty"`
	Key              string              `json:"key"`
	Title            string              `json:"title"`
	Children         []Permission        `json:"children,omitempty"`
	FieldPermissions []models.FieldGrant `json:"field_permissions,omitempty"`
}

func Permissions(items []models.AdminMenu) []Permission {
	var out []Permission
	for _, m := range items {
		if m.Type == "directory" || m.Key == "admin.dashboard" {
			continue
		}
		p := Permission{Key: m.Key, Title: m.Title}
		// 外链本身就是授权项，不生成一个虚拟的“查看”按钮。
		if m.Type == "button" || m.Type == "link" {
			p.Key = models.MenuPermission(m.Key, m.Type)
			out = append(out, p)
			continue
		}
		add := func(action, title string) {
			p.Children = append(p.Children, Permission{Key: m.Key + "." + action, Title: title})
		}
		add("index", "查看")
		p.FieldPermissions = m.FieldGrants(nil)
		for _, action := range m.Actions {
			add(action.Key, action.Title)
		}
		if strings.HasPrefix(m.Key, "app.") || slices.Contains([]string{"admin.tasks", "admin.users", "admin.roles", "admin.positions", "admin.departments", "admin.menus"}, m.Key) {
			add("store", "新增")
			add("update", "修改")
			add("destroy", "删除")
		}
		switch m.Key {
		case "admin.generator":
			add("write", "生成到项目")
		case "admin.settings":
			add("update", "修改")
			add("manage", "管理配置项")
			add("test-mail", "发送测试邮件")
			add("test-telegram", "发送 Telegram 测试消息")
			add("test-storage", "测试存储")
		case "admin.users":
			add("status", "更改状态")
			add("roles", "分配角色")
			add("home", "设置首页")
			add("password", "修改密码")
			add("cache", "清理缓存")
		case "admin.roles":
			add("permissions", "角色授权")
		case "admin.files":
			add("scan", "扫描")
			add("update", "保留管理")
			add("destroy", "永久删除")
		case "admin.attachments":
			add("store", "上传")
			add("download", "下载")
			add("share", "公开分享")
			add("update", "修改")
			add("destroy", "删除")
			add("categories", "管理分类")
		case "admin.cache":
			add("show", "查看内容")
			add("update", "编辑缓存")
			add("destroy", "清理")
		case "admin.devices":
			add("detail", "查看设备明细")
			add("identifier", "查看完整设备标识")
			add("errors", "查看客户端异常")
		case "admin.queues":
			add("retry", "重试")
			add("destroy", "删除失败任务")
		case "admin.login-logs", "admin.operation-logs", "admin.mail-logs":
			add("destroy", "清理")
		case "admin.tasks":
			add("run", "执行")
		case "admin.alerts":
			add("resolve", "处理告警")
			add("rules", "审计规则")
		}
		if m.Transfers {
			add("import", "导入")
			add("export", "导出")
		}
		out = append(out, p)
	}
	return out
}

// PermissionKeys includes every grant used by role seeding and contract checks.
func PermissionKeys(items []models.AdminMenu) []string {
	var keys []string
	for _, p := range Permissions(items) {
		if len(p.Children) == 0 {
			keys = append(keys, p.Key)
		}
		for _, child := range p.Children {
			keys = append(keys, child.Key)
		}
		for _, f := range p.FieldPermissions {
			for _, op := range models.FieldActions {
				if key := f.Actions[op]; key != "" {
					keys = append(keys, key)
				}
			}
		}
	}
	return keys
}

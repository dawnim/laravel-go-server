package services

import (
	"context"
	"fmt"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/db"
)

const (
	TempApplication   = "app:cache:%s:"
	TempServers       = "admin:%s:servers"
	LockFailedJob     = "admin:lock:failed-job:"
	TempAlert         = "admin:alert:"
	TempQueueSample   = "admin:queue-sample:"
	TempRestoring     = "admin:database:restoring"
	TempGateways      = "admin:gateways"
	TempSettings      = "admin:settings"
	TempDashboard     = "admin:dashboard:"
	LockDatabase      = "admin:lock:database:%s"
	LockTask          = "admin:lock:task:%s"
	LockTransfer      = "admin:transfer:"
	TempProcessStatus = "admin:status:"
	LockProcess       = "admin:process:"
	TempQueueMonitor  = "admin:%s:queues:"
	LockDirectory     = "admin:directory"
	LockFile          = "admin:file:"
	LockMessage       = "admin:message:"
	TempCaptcha       = "admin:captcha:"
	TempLogin         = "admin:login:"
)

// Low-volume directory changes share one lock so membership checks and deletions cannot race.
func ChangeDirectory(ctx context.Context, change func(context.Context) error) error {
	return cache.Lock(LockDirectory, 30*time.Second).BlockRun(ctx, 5*time.Second, func(ctx context.Context) error {
		return db.Transaction(ctx, change)
	})
}

// CacheEntry lists the Redis keys that may be inspected from the admin panel.
// Inspect exposes key names and TTLs. Reading or changing content is opt-in.
type CacheEntry struct {
	Name        string `json:"name"`
	Key         string `json:"key"`
	Description string `json:"description"`
	Connection  string `json:"connection"`
	Inspect     bool   `json:"inspect"`
	Clear       bool   `json:"clear"`
	Read        bool   `json:"read"`
	Update      bool   `json:"update"`
}

func CacheEntries(ctx context.Context) []CacheEntry {
	cfg := config.From(ctx)
	store, locks := cfg.Cache.RedisConnection, cfg.Cache.RedisLockConnection
	return []CacheEntry{
		{"application", fmt.Sprintf(TempApplication, cfg.App.Env) + "*", "业务缓存", store, true, true, true, true},
		{"settings", TempSettings, "系统设置", store, true, true, true, false},
		{"dashboard", TempDashboard + "*", "工作台年度统计", store, true, true, false, false},
		{"directory", LockDirectory, "组织权限变更锁", locks, true, false, false, false},
		{"database", fmt.Sprintf(LockDatabase, "*"), "数据库维护锁", locks, true, false, false, false},
		{"files", LockFile + "*", "文件内容去重锁", locks, false, false, false, false},
		{"tasks", fmt.Sprintf(LockTask, "*"), "定时任务锁", locks, true, false, false, false},
		{"servers", fmt.Sprintf(TempServers, cfg.App.Env), "服务节点心跳", "default", true, false, false, false},
		{"gateway", TempGateways + ":" + string(cfg.App.Env), "实时节点心跳", "default", true, false, false, false},
		{"worker", fmt.Sprintf(TempQueueMonitor, cfg.App.Env) + "*", "队列统计", "default", true, false, false, false},
		{"login", TempLogin + "*", "登录限流", store, false, false, false, false},
		{"captcha", TempCaptcha + "*", "图形验证码", store, false, false, false, false},
		{"transfer", LockTransfer + "*", "导入导出锁", locks, true, false, false, false},
		{"messages", LockMessage + "*", "消息去重锁", locks, false, false, false, false},
		{"alerts", TempAlert + "*", "运维告警", store, true, false, true, false},
		{"samples", TempQueueSample + "*", "队列采样", store, true, false, true, false},
		{"restoring", TempRestoring, "数据库恢复状态", store, true, false, false, false},
		{"status", TempProcessStatus + "*", "进程状态", store, true, false, false, false},
		{"process", LockProcess + "*", "进程管理锁", locks, true, false, false, false},
	}
}

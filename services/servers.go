package services

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"runtime"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/process"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/redis"
)

func SharedMonitor(cfg *config.Config) bool {
	return cfg.Cache.Store == "redis" || cfg.Queue.Connections[cfg.Queue.Default].Driver == "redis"
}

func serverKey(ctx context.Context) string {
	cfg := config.From(ctx)
	return cfg.Cache.Prefix + fmt.Sprintf(TempServers, cfg.App.Env)
}

func publishHeartbeat(ctx context.Context, key, id string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = redis.From(ctx).Pipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.HSet(ctx, key, id, data)
		pipe.Expire(ctx, key, time.Hour)
		return nil
	})
	return err
}

func (p *WorkerPool) ServerHeartbeat() laravel.Tick {
	return laravel.Tick{
		Name: "admin.server", Every: 5 * time.Second, Immediately: true, When: laravel.Host.IsServer,
		Run: func(ctx context.Context) error {
			return publishHeartbeat(ctx, serverKey(ctx), p.Node, ServerSnapshot(ctx))
		},
	}
}

func Servers(ctx context.Context) (map[string]map[string]any, error) {
	key := serverKey(ctx)
	client := redis.From(ctx)
	rows, err := client.HGetAll(ctx, key).Result()
	result := make(map[string]map[string]any, len(rows))
	if err != nil {
		return result, err
	}
	now := date.Now(ctx).Unix()
	var expired []string
	for node, raw := range rows {
		var snapshot map[string]any
		if err := json.Unmarshal([]byte(raw), &snapshot); err != nil {
			continue
		}
		updated, _ := snapshot["updated_at"].(float64)
		age := now - int64(updated)
		if age > 3600 {
			expired = append(expired, node)
		}
		if age <= 30 {
			result[node] = snapshot
		}
	}
	if len(expired) > 0 {
		client.HDel(ctx, key, expired...)
	}
	return result, nil
}

func ServerSnapshot(ctx context.Context) map[string]any {
	cfg := config.From(ctx)
	pool := db.From(ctx).Pool().Stats()
	server := laravel.ServicesOf[*WorkerPool](ctx)
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	result := map[string]any{
		"name": cfg.App.Name, "environment": cfg.App.Env, "release": server.Version,
		"heap_sys": stats.HeapSys, "runtime_bytes": stats.Sys, "gc_pause_ms": stats.PauseTotalNs / 1e6,
		"wait_ms": pool.WaitDuration.Milliseconds(), "max_open": pool.MaxOpenConnections, "max_idle_closed": pool.MaxIdleClosed, "max_lifetime_closed": pool.MaxLifetimeClosed,
		"node": server.Node,
		"pid":  os.Getpid(), "os": runtime.GOOS, "arch": runtime.GOARCH, "cores": runtime.NumCPU(), "version": runtime.Version(), "framework": laravel.Version,
		"goroutines": runtime.NumGoroutine(), "heap": stats.HeapAlloc, "gc": stats.NumGC,
		"dialect": db.From(ctx).Dialect().String(), "open": pool.OpenConnections, "in_use": pool.InUse, "idle": pool.Idle,
		"wait": pool.WaitCount, "updated_at": date.Now(ctx).Unix(),
	}
	if host, err := host.InfoWithContext(ctx); err == nil {
		result["hostname"], result["platform"], result["uptime"], result["processes"] = host.Hostname, host.Platform+" "+host.PlatformVersion, host.Uptime, host.Procs
	}
	if proc, err := process.NewProcessWithContext(ctx, int32(os.Getpid())); err == nil {
		if usage, err := proc.CPUPercentWithContext(ctx); err == nil {
			result["process_cpu"] = usage
		}
		if threads, err := proc.NumThreadsWithContext(ctx); err == nil {
			result["threads"] = threads
		}
		if memory, err := proc.MemoryInfoWithContext(ctx); err == nil {
			result["rss"] = memory.RSS
		}
		if created, err := proc.CreateTimeWithContext(ctx); err == nil {
			result["started_at"] = created / 1000
		}
	}
	if cpus, err := cpu.InfoWithContext(ctx); err == nil && len(cpus) > 0 {
		result["cpu_model"] = cpus[0].ModelName
	}
	if avg, err := load.AvgWithContext(ctx); err == nil {
		result["load"] = []float64{avg.Load1, avg.Load5, avg.Load15}
	}
	if m, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		result["memory"] = m.UsedPercent
		result["memory_total"] = m.Total
		result["memory_used"] = m.Used
	}
	if d, err := disk.UsageWithContext(ctx, cfg.App.BasePath); err == nil {
		result["disk_type"] = d.Fstype
		result["disk"] = d.UsedPercent
		result["disk_total"] = d.Total
		result["disk_used"] = d.Used
	}
	if load, err := cpu.PercentWithContext(ctx, 100*time.Millisecond, false); err == nil && len(load) > 0 {
		result["cpu"] = load[0]
	}
	return result
}

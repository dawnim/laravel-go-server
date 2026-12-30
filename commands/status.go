package commands

import (
	"context"
	"encoding/json/v2"
	"errors"
	"flag"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/date"

	"github.com/dawnim/laravel-go-server/services"
)

type Status struct {
	pool   *services.WorkerPool
	wait   time.Duration
	asJSON bool
}

func (*Status) Name() string        { return "admin:status" }
func (*Status) Description() string { return "查看当前节点进程与就绪状态" }

func (s *Status) Flags(flags *flag.FlagSet) {
	flags.DurationVar(&s.wait, "wait", 0, "等待服务就绪的时间，例如 30s")
	flags.BoolVar(&s.asJSON, "json", false, "输出 JSON")
}

type report struct {
	Version   string   `json:"version"`
	Node      string   `json:"node"`
	UpdatedAt int64    `json:"updated_at"`
	Ready     bool     `json:"ready"`
	LastScale string   `json:"last_scale,omitzero"`
	Processes []*child `json:"processes"`
}

func statusKey(pool *services.WorkerPool) string {
	return services.TempProcessStatus + pool.Node
}

func (s *Status) Run(ctx context.Context, c *console.Console) error {
	deadline := date.Now(ctx).Add(s.wait)
	var info report
	for {
		result, found, err := cache.Get[report](ctx, statusKey(s.pool))
		if err != nil {
			return err
		}
		info = result
		info.Node = s.pool.Node
		if found && info.Ready || !date.Now(ctx).Before(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}

	if s.asJSON {
		if err := json.MarshalWrite(c.Stdout(), info); err != nil {
			return err
		}
		c.Line("")
	} else {
		c.Linef("节点 %s  版本 %s", info.Node, info.Version)
		var rows [][]string
		for _, item := range info.Processes {
			state := "等待就绪"
			if item.Ready {
				state = "运行中"
			} else if item.Draining {
				state = "排空中"
			}
			rows = append(rows, []string{item.Role, item.Queue, strconv.Itoa(item.PID), state, item.LastError})
		}
		c.Table([]string{"角色", "队列", "PID", "状态", "最近异常"}, rows)
		if info.LastScale != "" {
			c.Line(info.LastScale)
		}
	}
	if !info.Ready {
		return errors.New("当前节点尚未就绪")
	}

	return nil
}

func (m *manager) report(ctx context.Context, now time.Time, sample bool) {
	cfg := config.From(ctx)
	var workers []services.Worker
	var err error
	for _, item := range m.children {
		if item.Queue != "" {
			workers, err = services.Workers(ctx)
			break
		}
	}
	for _, item := range m.children {
		item.Ready = false
		if item.running == nil || item.Draining {
			continue
		}
		switch item.Role {
		case "http":
			item.Ready = healthy(ctx, cfg.Server.Host, cfg.Server.Port, "/up")
		case "ws":
			item.Ready = healthy(ctx, cfg.Reverb.Host, cfg.Reverb.Port, strings.TrimSuffix(cfg.Reverb.Path, "/")+"/up")
		case "schedule", "telegram":
			item.Ready = true
		default:
			for _, w := range workers {
				if w.Node == m.pool.Node && w.PID == item.PID && w.Online && w.UpdatedAt >= item.StartedAt {
					item.Ready = true
					break
				}
			}
		}
	}

	if sample && m.dynamic() {
		if reason := m.scale(ctx, workers, err == nil); reason != "" {
			m.lastScale = reason
			m.console.Info(reason)
			if err := services.RecordScaling(ctx, m.pool.Node, reason); err != nil {
				m.console.Warnf("未能记录伸缩事件: %v", err)
			}
		}
	}
	info := report{
		Version: m.pool.Version, Node: m.pool.Node, UpdatedAt: now.Unix(), LastScale: m.lastScale,
		Processes: m.children, Ready: true,
	}
	for _, item := range m.children {
		// 外部机器人的可用性不影响站点启动与发布。
		if item.Role != "telegram" {
			info.Ready = info.Ready && item.Ready
		}
	}
	m.ready = info.Ready
	if err := cache.Put(ctx, statusKey(m.pool), info, 15*time.Second); err != nil {
		m.console.Warnf("进程状态未同步: %v", err)
	}
}

func healthy(ctx context.Context, host string, port int, path string) bool {
	if host == "" || host == "0.0.0.0" {
		host = "127.0.0.1"
	}
	if host == "::" {
		host = "::1"
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	url := "http://" + net.JoinHostPort(host, strconv.Itoa(port)) + path
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return false
	}
	response.Body.Close()

	return response.StatusCode == http.StatusOK
}

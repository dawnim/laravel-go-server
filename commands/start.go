package commands

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/date"
	"go.laravel.com/process"

	"github.com/dawnim/laravel-go-server/services"
	"github.com/dawnim/laravel-go-server/support/telegram"
)

type Queues struct {
	Serial   []string
	Parallel []string
}

func RegisterProcesses(r *laravel.Registrar, queues Queues) {
	cfg, env := r.Config(), r.Env()
	concurrency, limit := 2, 3
	if cfg.App.Env == config.Production {
		concurrency, limit = 4, 4
	}
	node, _ := os.Hostname()
	pool := &services.WorkerPool{
		Version:      env.String("APP_VERSION", "dev"),
		Node:         env.String("ADMIN_NODE_ID", node),
		WebSockets:   cfg.Broadcasting.Connection == "reverb",
		WSScaling:    env.Bool("REVERB_SCALING_ENABLED"),
		MaxProcesses: env.Int("ADMIN_QUEUE_MAX_PROCESSES", limit),
		Metrics:      env.Bool("ADMIN_QUEUE_METRICS", cfg.Queue.Default == "redis"),
	}
	pool.Queues = queues.workers(cfg, env.Int("ADMIN_QUEUE_CONCURRENCY", concurrency))
	r.Services(pool)
	r.Commands(&Start{pool: pool}, &Status{pool: pool})
	r.Ticks(pool.Heartbeat())
	if services.SharedMonitor(cfg) {
		r.Ticks(pool.ServerHeartbeat())
	}
	if pool.Metrics {
		services.RegisterQueueMetrics(r)
	}
}

func (q Queues) workers(cfg *config.Config, concurrency int) []services.WorkerQueue {
	var workers []services.WorkerQueue
	add := func(group, connection, name string, slots int) {
		workers = append(workers, services.WorkerQueue{Group: group, Connection: connection, Name: name, Concurrency: slots})
	}

	conn := cfg.Queue.Default
	driver := cfg.Queue.Connections[conn]
	for _, name := range q.Serial {
		add("serial", conn, name, 1)
	}
	if q.Parallel == nil && driver.Driver != "sync" && driver.Driver != "discard" {
		q.Parallel = []string{driver.Queue}
	}
	for _, name := range q.Parallel {
		add("parallel", conn, name, concurrency)
	}

	b := cfg.Broadcasting
	if b.Connection == "reverb" {
		if b.QueueConnection != "" {
			conn = b.QueueConnection
		}
		target := cfg.Queue.Connections[conn]
		name := b.Queue
		if name == "" {
			name = target.Queue
		}
		if target.Driver != "sync" && target.Driver != "discard" && !slices.ContainsFunc(workers, func(w services.WorkerQueue) bool {
			return w.Connection == conn && w.Name == name
		}) {
			add("parallel", conn, name, concurrency)
			workers[len(workers)-1].Broadcast = true
		}
	}

	return workers
}

type Start struct {
	pool *services.WorkerPool
	only string
}

func (*Start) Name() string        { return "admin:start" }
func (*Start) Description() string { return "启动 HTTP、队列、调度、Telegram 和实时服务" }
func (*Start) LongRunning() bool   { return true }

func (s *Start) Flags(flags *flag.FlagSet) {
	flags.StringVar(&s.only, "only", "", "只启动指定服务，可选 http,serial,parallel,schedule,ws,telegram")
}

func (s *Start) Run(ctx context.Context, c *console.Console) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	m, err := s.plan(config.From(ctx))
	if err != nil {
		return err
	}
	m.exe, m.console = exe, c
	m.runner = process.Timeout(0).Quietly().Stdout(c.Stdout()).Stderr(c.Stderr())

	return m.run(ctx)
}

func (s *Start) plan(cfg *config.Config) (*manager, error) {
	roles := []string{"http", "serial", "parallel", "schedule", "ws", "telegram"}
	enabled := roles
	if s.only != "" {
		enabled = strings.Split(s.only, ",")
		for _, role := range enabled {
			if !slices.Contains(roles, role) {
				return nil, fmt.Errorf("未知服务 %q，可选 %s", role, strings.Join(roles, ","))
			}
		}
	}

	m := &manager{pool: s.pool}
	if s.only != "" && slices.Contains(enabled, "telegram") {
		if !telegram.Supported(cfg) {
			return nil, errors.New("Telegram 需要使用 Redis 或数据库队列和共享缓存")
		}
		m.telegram = &telegramSupervisor{}
	}
	if slices.Contains(enabled, "http") {
		m.children = append(m.children, &child{Role: "http", args: []string{"serve"}})
	}
	seen := map[string]bool{}
	for _, q := range s.pool.Queues {
		if q.Name == "" || strings.ContainsAny(q.Name, ", \t\n") || seen[q.Key()] {
			return nil, fmt.Errorf("非法或重复的队列 %q", q.Key())
		}
		seen[q.Key()] = true
		if !slices.Contains(enabled, q.Group) {
			continue
		}
		if q.Concurrency < 1 || q.Concurrency > 65535 {
			return nil, errors.New("ADMIN_QUEUE_CONCURRENCY 必须在 1 到 65535 之间")
		}
		m.children = append(m.children, worker(q))
		if q.Group == "serial" {
			m.owners = append(m.owners, "serial:"+q.Key())
			if q.Name == telegram.Queue {
				m.telegram = &telegramSupervisor{}
			}
		} else {
			m.parallel = append(m.parallel, pressure{queue: q})
		}
	}
	if len(m.parallel) > s.pool.MaxProcesses {
		return nil, fmt.Errorf("并发队列需要 %d 个常驻进程，超过 ADMIN_QUEUE_MAX_PROCESSES=%d", len(m.parallel), s.pool.MaxProcesses)
	}
	if m.dynamic() {
		for _, p := range m.parallel {
			m.owners = append(m.owners, "scale:"+p.queue.Key())
		}
	}
	if slices.Contains(enabled, "schedule") {
		m.children = append(m.children, &child{Role: "schedule", args: []string{"schedule:work"}})
		m.owners = append(m.owners, "schedule")
	}
	if slices.Contains(enabled, "ws") && (s.pool.WebSockets || s.only != "") {
		m.children = append(m.children, &child{Role: "ws", args: []string{"admin:ws"}})
	}
	if len(m.children) == 0 && m.telegram == nil {
		return nil, errors.New("未配置可启动的服务")
	}
	if len(m.owners) > 0 && (cfg.Cache.Store == "memory" || cfg.Cache.Store == "discard") {
		return nil, errors.New("调度、串行和动态伸缩需要共享缓存，请设置 CACHE_STORE=redis 或 database")
	}

	return m, nil
}

type manager struct {
	pool      *services.WorkerPool
	telegram  *telegramSupervisor
	children  []*child
	owners    []string
	parallel  []pressure
	exe       string
	runner    *process.Runner
	lastScale string
	ready     bool
	console   *console.Console
}

type child struct {
	Role      string `json:"role"`
	Queue     string `json:"queue,omitzero"`
	PID       int    `json:"pid"`
	StartedAt int64  `json:"started_at"`
	Ready     bool   `json:"ready"`
	Draining  bool   `json:"draining"`
	LastError string `json:"last_error,omitzero"`

	args    []string
	running *process.Running
	retryAt time.Time
	backoff time.Duration
}

func worker(q services.WorkerQueue) *child {
	return &child{
		Role: q.Group, Queue: q.Key(),
		args: []string{"queue:work", "--queue=" + q.Name, "--concurrency=" + strconv.Itoa(q.Concurrency), "--sleep=1", q.Connection},
	}
}

func (m *manager) run(ctx context.Context) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var locks []*cache.AtomicLock
	for _, name := range m.owners {
		lock := cache.Lock(services.LockProcess+name, time.Minute)
		ok, err := lock.Acquire(ctx)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("服务 %s 已在运行", name)
		}
		defer lock.Release(context.WithoutCancel(ctx))
		locks = append(locks, lock)
	}

	stop, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		renew(ctx, locks, stop, cancel)
	}()
	defer func() {
		m.shutdown(context.WithoutCancel(ctx))
		close(stop)
		<-finished
	}()

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for tick := 0; ctx.Err() == nil; tick++ {
		now := date.Now(ctx)
		if m.reconcile(ctx, now) || !m.ready || tick%5 == 0 {
			m.report(ctx, now, tick > 0 && tick%5 == 0)
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	if errors.Is(context.Cause(ctx), context.Canceled) {
		return nil
	}

	return context.Cause(ctx)
}

// Keep leases through graceful shutdown while the last job is still running.
func renew(ctx context.Context, locks []*cache.AtomicLock, stop <-chan struct{}, cancel context.CancelCauseFunc) {
	ctx = context.WithoutCancel(ctx)
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			for _, lock := range locks {
				ok, err := lock.Refresh(ctx)
				if err != nil {
					cancel(fmt.Errorf("续租失败: %w", err))
					return
				}
				if !ok {
					cancel(errors.New("已失去进程管理权"))
					return
				}
			}
		}
	}
}

func (m *manager) reconcile(ctx context.Context, now time.Time) bool {
	changed := false
	if m.telegram != nil && !now.Before(m.telegram.next) {
		changed = m.syncTelegram(ctx, now)
	}
	for i := len(m.children) - 1; i >= 0 && ctx.Err() == nil; i-- {
		item := m.children[i]
		if item.running != nil {
			select {
			case <-item.running.Done():
			default:
				continue
			}
			changed = true
			if item.Queue != "" {
				_ = m.pool.ForgetWorker(ctx, item.PID)
			}
			if item.Draining {
				m.children = slices.Delete(m.children, i, i+1)
				continue
			}
			res, err := item.running.Wait()
			if item.Role == "telegram" && err == nil && res.ExitCode == webhookExit {
				item.running, item.PID, item.Ready = nil, 0, false
				item.LastError = telegram.ErrWebhook.Error()
				item.retryAt = now.Add(5 * time.Minute)
				continue
			}
			if err == nil {
				err = fmt.Errorf("进程 %d 退出，状态码 %d", item.PID, res.ExitCode)
			}
			m.restart(item, now, err)
			continue
		}
		if now.Before(item.retryAt) {
			continue
		}

		changed = true
		// The native runner kills the group on context cancellation. Signal it ourselves so workers drain.
		runner := m.runner
		if item.Role == "telegram" {
			runner = runner.Env(telegram.PollOwnerEnv, m.telegram.lock.Owner())
		}
		p, err := runner.Start(context.WithoutCancel(ctx), m.exe, item.args...)
		if err != nil {
			m.restart(item, now, err)
			continue
		}
		item.running, item.PID, item.StartedAt = p, p.PID(), now.Unix()
		item.LastError = ""
		m.console.Infof("[%d] %s", p.PID(), strings.Join(item.args, " "))
	}

	return changed
}

func (m *manager) restart(item *child, now time.Time, err error) {
	if now.Unix()-item.StartedAt > 60 && item.running != nil {
		item.backoff = 0
	}
	item.running, item.PID, item.Ready, item.LastError = nil, 0, false, err.Error()
	item.backoff = min(max(time.Second, item.backoff*2), 30*time.Second)
	item.retryAt = now.Add(item.backoff)
	m.console.Warnf("%s %s，%s 后重启", item.Role, err, item.backoff)
}

func (m *manager) shutdown(ctx context.Context) {
	_ = cache.Forget(ctx, statusKey(m.pool))
	var drain sync.WaitGroup
	for _, item := range m.children {
		if item.running == nil {
			continue
		}
		drain.Go(func() {
			if !item.Draining {
				_ = item.running.Signal(syscall.SIGTERM)
			}
			_, _ = item.running.Wait()
			if item.Queue != "" {
				_ = m.pool.ForgetWorker(ctx, item.PID)
			}
		})
	}
	drain.Wait()
	if m.telegram != nil && m.telegram.lock != nil {
		_, _ = m.telegram.lock.Release(ctx)
	}
}

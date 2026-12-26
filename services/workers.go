package services

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/queue"
	"go.laravel.com/redis"
)

const queuesPaused = "laravel:queues-paused"

type WorkerPool struct {
	Version      string
	Node         string
	Queues       []WorkerQueue
	MaxProcesses int
	WebSockets   bool
	Metrics      bool
}

type WorkerQueue struct {
	Connection  string `json:"connection"`
	Name        string `json:"name"`
	Group       string `json:"group"`
	Concurrency int    `json:"concurrency"`
	Broadcast   bool   `json:"broadcast,omitzero"`
}

func (q WorkerQueue) Key() string {
	return q.Connection + ":" + q.Name
}

type QueueDepth struct {
	Available bool  `json:"available"`
	Paused    bool  `json:"paused"`
	Pending   int64 `json:"pending"`
	Delayed   int64 `json:"delayed"`
	Reserved  int64 `json:"reserved"`
	OldestAt  int64 `json:"oldest_at,omitzero"`
}

func (q WorkerQueue) Depth(ctx context.Context) (QueueDepth, error) {
	sizes, ok, err := queue.From(ctx).Sizes(ctx, q.Connection, q.Name)
	if err != nil || !ok {
		return QueueDepth{}, err
	}
	paused, err := q.paused(ctx)
	if err != nil {
		return QueueDepth{}, err
	}

	depth := QueueDepth{
		Available: true, Paused: paused,
		Pending: sizes.Pending, Delayed: sizes.Delayed, Reserved: sizes.Reserved,
	}
	if !sizes.OldestPending.IsZero() {
		depth.OldestAt = sizes.OldestPending.Unix()
	}

	return depth, nil
}

// v0.5.0 only exposes the pause state through queue:pause's shared cache keys.
func (q WorkerQueue) paused(ctx context.Context) (bool, error) {
	all, err := cache.Has(ctx, queuesPaused)
	if err != nil || all {
		return all, err
	}

	return cache.Has(ctx, "laravel:queue-paused:"+q.Key())
}

type Worker struct {
	Version     string   `json:"version"`
	Node        string   `json:"node"`
	PID         int      `json:"pid"`
	Connection  string   `json:"connection"`
	Queues      []string `json:"queues"`
	Concurrency int      `json:"concurrency"`
	Goroutines  int      `json:"goroutines"`
	HeapBytes   uint64   `json:"heap_bytes"`
	StartedAt   int64    `json:"started_at"`
	UpdatedAt   int64    `json:"updated_at"`
	Online      bool     `json:"online"`
}

func (w Worker) ID() string {
	return w.Node + ":" + strconv.Itoa(w.PID)
}

func (w Worker) Works(q WorkerQueue) bool {
	return w.Connection == q.Connection && slices.Contains(w.Queues, q.Name)
}

func workerKey(ctx context.Context, suffix string) string {
	cfg := config.From(ctx)

	return cfg.Cache.Prefix + fmt.Sprintf(TempQueueMonitor, cfg.App.Env) + suffix
}

func (p *WorkerPool) Heartbeat() laravel.Tick {
	w := Worker{Version: p.Version, Node: p.Node, PID: os.Getpid(), Concurrency: workerConcurrency(os.Args)}

	return laravel.Tick{
		Name: "admin.worker", Every: 10 * time.Second, Immediately: true,
		When: laravel.Host.IsWorker,
		Run: func(ctx context.Context) error {
			host, _ := laravel.CurrentHost(ctx)
			w.Connection, w.Queues = host.Connection, host.Queues
			w.UpdatedAt = date.Now(ctx).Unix()
			w.StartedAt = cmp.Or(w.StartedAt, w.UpdatedAt)
			w.Goroutines = runtime.NumGoroutine()
			var stats runtime.MemStats
			runtime.ReadMemStats(&stats)
			w.HeapBytes = stats.HeapAlloc

			data, err := json.Marshal(w)
			if err != nil {
				return err
			}
			key := workerKey(ctx, "workers")
			_, err = redis.From(ctx).Pipelined(ctx, func(pipe redis.Pipeliner) error {
				pipe.HSet(ctx, key, w.ID(), data)
				pipe.Expire(ctx, key, time.Hour)

				return nil
			})

			return err
		},
	}
}

// The native Host exposes the queues but not queue:work's concurrency flag.
func workerConcurrency(args []string) int {
	for i, arg := range args {
		name, value, set := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if name != "concurrency" {
			continue
		}
		if !set && i+1 < len(args) {
			value = args[i+1]
		}
		if n, err := strconv.Atoi(value); err == nil {
			return n
		}
	}

	return 1
}

func Workers(ctx context.Context) ([]Worker, error) {
	client := redis.From(ctx)
	key := workerKey(ctx, "workers")
	rows, err := client.HGetAll(ctx, key).Result()
	if err != nil {
		return nil, err
	}

	now := date.Now(ctx).Unix()
	workers := make([]Worker, 0, len(rows))
	var expired []string
	for id, row := range rows {
		var worker Worker
		if err := json.Unmarshal([]byte(row), &worker); err != nil {
			return nil, fmt.Errorf("decode worker %s: %w", id, err)
		}
		if now-worker.UpdatedAt > 3600 {
			expired = append(expired, id)
			continue
		}
		worker.Online = now-worker.UpdatedAt <= 30
		workers = append(workers, worker)
	}
	if len(expired) > 0 {
		client.HDel(ctx, key, expired...)
	}
	slices.SortFunc(workers, func(a, b Worker) int { return strings.Compare(a.ID(), b.ID()) })

	return workers, nil
}

func (p *WorkerPool) ForgetWorker(ctx context.Context, pid int) error {
	worker := Worker{Node: p.Node, PID: pid}

	return redis.From(ctx).HDel(ctx, workerKey(ctx, "workers"), worker.ID()).Err()
}

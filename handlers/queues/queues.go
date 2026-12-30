package queues

import (
	laravel "go.laravel.com"
	"go.laravel.com/date"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/services"
)

type summary struct {
	services.WorkerQueue
	services.QueueDepth
	WorkerIDs []string `json:"worker_ids"`
	Workers   int      `json:"workers"`
	Capacity  int      `json:"capacity"`
	Succeeded int      `json:"succeeded"`
	Failed    int      `json:"failed"`
	Attempts  int      `json:"attempts"`
	TotalMS   int64    `json:"total_ms"`
	Trend     [5]int   `json:"trend"`
}

func Index(r *web.Request) *web.Response {
	pool := laravel.ServicesOf[*services.WorkerPool](r)
	workers, err := services.Workers(r)
	if err != nil {
		return web.Fail(err)
	}
	online := 0
	for _, worker := range workers {
		if worker.Online {
			online++
		}
	}
	var metrics []services.QueueMetric
	if pool.Metrics {
		metrics, err = services.QueueMetrics(r, 5)
		if err != nil {
			return web.Fail(err)
		}
	}

	now := date.Now(r)
	items := make([]summary, 0, len(pool.Queues))
	for _, q := range pool.Queues {
		depth, err := q.Depth(r)
		if err != nil {
			return web.Fail(err)
		}
		item := summary{WorkerQueue: q, QueueDepth: depth}
		if q.Broadcast {
			item.Group = "broadcast"
		}
		for _, w := range workers {
			if w.Online && w.Works(q) {
				item.Workers++
				item.WorkerIDs = append(item.WorkerIDs, w.ID())
				item.Capacity += w.Concurrency
			}
		}
		for _, m := range metrics {
			if m.Connection == q.Connection && m.Queue == q.Name {
				item.Succeeded += m.Succeeded
				item.Failed += m.Failed
				n := m.Succeeded + m.Failed + m.Retrying + m.Released + m.Skipped
				item.Attempts += n
				item.TotalMS += m.TotalMS
				if i := 4 - (now.Unix()/60 - m.Minute/60); i >= 0 && i < 5 {
					item.Trend[i] += n
				}
			}
		}
		items = append(items, item)
	}

	scaling, err := services.ScalingHistory(r)
	if err != nil {
		return web.Fail(err)
	}
	return handlers.OK(map[string]any{
		"scaling": scaling,
		"items":   items, "max_processes": pool.MaxProcesses, "online_workers": online,
		"updated_at": now.Unix(), "metrics_enabled": pool.Metrics,
	})
}

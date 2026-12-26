package queuemetrics

import (
	"cmp"
	"slices"

	laravel "go.laravel.com"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/services"
)

type filters struct {
	Queue   string `json:"queue"`
	Job     string `json:"job"`
	Minutes int    `json:"minutes"`
}

func Index(r *web.Request) *web.Response {
	pool := laravel.ServicesOf[*services.WorkerPool](r)
	if !pool.Metrics {
		return handlers.OK(map[string]any{"items": []services.QueueMetric{}, "metrics_enabled": false})
	}
	filter, err := r.Query[filters]()
	if err != nil {
		return web.Fail(err)
	}
	minutes := min(max(cmp.Or(filter.Minutes, 60), 1), 1440)
	metrics, err := services.QueueMetrics(r, minutes)
	if err != nil {
		return web.Fail(err)
	}
	metrics = slices.DeleteFunc(metrics, func(m services.QueueMetric) bool {
		return filter.Queue != "" && m.Queue != filter.Queue || filter.Job != "" && m.Job != filter.Job
	})

	return handlers.OK(map[string]any{"items": metrics, "metrics_enabled": true})
}

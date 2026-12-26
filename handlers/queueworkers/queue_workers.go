package queueworkers

import (
	"maps"
	"slices"

	"go.laravel.com/cache"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/services"
)

type filters struct {
	Queue string `json:"queue"`
}

func Index(r *web.Request) *web.Response {
	filter, err := r.Query[filters]()
	if err != nil {
		return web.Fail(err)
	}
	workers, err := services.Workers(r)
	if err != nil {
		return web.Fail(err)
	}
	if filter.Queue != "" {
		workers = slices.DeleteFunc(workers, func(w services.Worker) bool {
			return !slices.Contains(w.Queues, filter.Queue)
		})
	}

	// Read the same per-node reports as admin:status, without exposing arguments.
	nodes := map[string]string{}
	for _, worker := range workers {
		nodes[services.TempProcessStatus+worker.Node] = worker.Node
	}
	reports, err := cache.Many[struct {
		Reason string `json:"last_scale"`
	}](r, slices.Collect(maps.Keys(nodes))...)
	if err != nil {
		return web.Fail(err)
	}
	latest := map[string]string{}
	for key, report := range reports {
		if report.Reason != "" {
			latest[nodes[key]] = report.Reason
		}
	}
	return handlers.OK(map[string]any{"items": workers, "total": len(workers), "last_scales": latest})
}

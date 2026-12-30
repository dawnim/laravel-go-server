package monitor

import (
	"maps"
	"slices"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/services"
)

func Show(r *web.Request) *web.Response {
	local := laravel.ServicesOf[*services.WorkerPool](r).Node
	nodes := map[string]map[string]any{}
	shared := services.SharedMonitor(config.From(r))
	var err error
	if shared {
		nodes, err = services.Servers(r)
	}
	if nodes[local] == nil {
		nodes[local] = services.ServerSnapshot(r)
	}
	selected := r.URL.Query().Get("node")
	result := nodes[selected]
	if result == nil {
		result = nodes[local]
		result["offline"] = selected != ""
	}
	result["nodes"] = slices.Sorted(maps.Keys(nodes))
	gateways, gateErr := services.Gateways(r)
	if shared {
		result["redis"] = err == nil && gateErr == nil
	} else if gateErr != nil {
		return web.Fail(gateErr)
	}
	result["gateways"] = gateways
	return handlers.OK(result).WithHeader("Cache-Control", "no-store")
}

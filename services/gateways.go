package services

import (
	"context"
	"encoding/json/v2"
	"os"
	"strconv"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/redis"

	"github.com/dawnim/laravel-go-server/internal/reverb"
)

type Gateway struct {
	Node      string `json:"node"`
	PID       int    `json:"pid"`
	UpdatedAt int64  `json:"updated_at"`
	reverb.Stats
}

func gatewayKey(ctx context.Context) string {
	cfg := config.From(ctx)
	if !SharedMonitor(cfg) {
		return TempGateways + ":" + laravel.ServicesOf[*WorkerPool](ctx).Node
	}
	return cfg.Cache.Prefix + TempGateways + ":" + string(cfg.App.Env)
}

func PublishGateway(ctx context.Context, g *reverb.Gateway) {
	pool := laravel.ServicesOf[*WorkerPool](ctx)
	node := Gateway{Node: pool.Node, PID: os.Getpid()}
	id := node.Node + ":" + strconv.Itoa(node.PID)
	key := gatewayKey(ctx)
	shared := SharedMonitor(config.From(ctx))
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			final, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			defer cancel()
			if shared {
				redis.From(final).HDel(final, key, id)
			} else {
				_ = cache.Forget(final, key)
			}
			return
		case <-tick.C:
			node.UpdatedAt = date.Now(ctx).Unix()
			node.Stats = g.Stats()
			if shared {
				_ = publishHeartbeat(ctx, key, id, node)
			} else {
				_ = cache.Put(ctx, key, node, 20*time.Second)
			}
		}
	}
}

func Gateways(ctx context.Context) ([]Gateway, error) {
	key := gatewayKey(ctx)
	if !SharedMonitor(config.From(ctx)) {
		node, found, err := cache.Get[Gateway](ctx, key)
		if !found {
			return nil, err
		}
		return []Gateway{node}, nil
	}
	client := redis.From(ctx)
	entries, err := client.HGetAll(ctx, key).Result()
	if err != nil {
		return nil, err
	}
	now := date.Now(ctx).Unix()
	var result []Gateway
	var expired []string
	for id, raw := range entries {
		var g Gateway
		if err := json.Unmarshal([]byte(raw), &g); err != nil {
			return nil, err
		}
		if now-g.UpdatedAt > 3600 {
			expired = append(expired, id)
			continue
		}
		g.Ready = g.Ready && now-g.UpdatedAt < 20
		result = append(result, g)
	}
	if len(expired) > 0 {
		client.HDel(ctx, key, expired...)
	}
	return result, nil
}

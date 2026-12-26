package services

import (
	"context"
	"encoding/json/v2"
	"os"
	"strconv"
	"time"

	laravel "go.laravel.com"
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
	return cfg.Cache.Prefix + TempGateways + ":" + string(cfg.App.Env)
}

func PublishGateway(ctx context.Context, g *reverb.Gateway) {
	pool := laravel.ServicesOf[*WorkerPool](ctx)
	node := Gateway{Node: pool.Node, PID: os.Getpid()}
	id := node.Node + ":" + strconv.Itoa(node.PID)
	key := gatewayKey(ctx)
	client := redis.From(ctx)
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			final, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			defer cancel()
			client.HDel(final, key, id)
			return
		case <-tick.C:
			node.UpdatedAt = date.Now(ctx).Unix()
			node.Stats = g.Stats()
			data, err := json.Marshal(node)
			if err == nil {
				client.HSet(ctx, key, id, data)
				client.Expire(ctx, key, time.Hour)
			}
		}
	}
}

func Gateways(ctx context.Context) ([]Gateway, error) {
	key := gatewayKey(ctx)
	client := redis.From(ctx)
	entries, err := client.HGetAll(ctx, key).Result()
	if err != nil {
		return nil, err
	}
	now := date.Now(ctx).Unix()
	var result []Gateway
	for id, raw := range entries {
		var g Gateway
		if err := json.Unmarshal([]byte(raw), &g); err != nil {
			return nil, err
		}
		if now-g.UpdatedAt > 3600 {
			client.HDel(ctx, key, id)
			continue
		}
		g.Ready = g.Ready && now-g.UpdatedAt < 20
		result = append(result, g)
	}
	return result, nil
}

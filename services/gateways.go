package services

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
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

func (g Gateway) id() string { return g.Node + ":" + strconv.Itoa(g.PID) }

func (g Gateway) presenceKey(ctx context.Context) string {
	cfg := config.From(ctx)
	return cfg.Cache.Prefix + fmt.Sprintf(TempPresence, cfg.App.Env, cfg.Broadcasting.Connections["reverb"].AppID) + g.id()
}

func gatewayKey(ctx context.Context) (string, bool) {
	cfg := config.From(ctx)
	pool := laravel.ServicesOf[*WorkerPool](ctx)
	if !pool.WSScaling && !SharedMonitor(cfg) {
		return TempGateways + ":" + pool.Node, false
	}
	return cfg.Cache.Prefix + TempGateways + ":" + string(cfg.App.Env), true
}

func PublishGateway(ctx context.Context, g *reverb.Gateway) {
	pool := laravel.ServicesOf[*WorkerPool](ctx)
	node := Gateway{Node: pool.Node, PID: os.Getpid()}
	id, presence := node.id(), node.presenceKey(ctx)
	key, shared := gatewayKey(ctx)
	reset := true
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			final, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			defer cancel()
			if shared {
				redis.From(final).HDel(final, key, id)
				if node.Scaling {
					redis.From(final).Del(final, presence)
				}
			} else {
				_ = cache.Forget(final, key)
			}
			return
		case <-tick.C:
			node.UpdatedAt = date.Now(ctx).Unix()
			node.Stats = g.Stats()
			if node.Scaling {
				reset = g.SyncPresence(ctx, presence, 20*time.Second, reset) != nil
			}
			if shared {
				_ = publishHeartbeat(ctx, key, id, node)
			} else {
				_ = cache.Put(ctx, key, node, 20*time.Second)
			}
		}
	}
}

func Gateways(ctx context.Context) ([]Gateway, error) {
	key, shared := gatewayKey(ctx)
	if !shared {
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

// OnlineUsers returns distinct account IDs from authenticated personal channels.
// The host supplies the namespace (e.g. "user."), never a session or socket ID.
func OnlineUsers(ctx context.Context, prefix string) ([]string, error) {
	cfg := config.From(ctx).Broadcasting
	if cfg.Connection != "reverb" {
		return nil, nil
	}
	prefix = "presence-" + prefix
	var channels []string
	var err error
	if laravel.ServicesOf[*WorkerPool](ctx).WSScaling {
		var nodes []Gateway
		nodes, err = Gateways(ctx)
		if err != nil {
			return nil, err
		}
		var keys []string
		for _, node := range nodes {
			if node.Ready && node.Scaling {
				keys = append(keys, node.presenceKey(ctx))
			}
		}
		if len(keys) == 0 {
			return nil, nil
		}
		channels, err = redis.From(ctx).SUnion(ctx, keys...).Result()
	} else {
		c := cfg.Connections["reverb"]
		channels, err = reverb.Channels(ctx, c.URL, c.AppID, c.Key, c.Secret, prefix)
	}
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(channels))
	for _, name := range channels {
		if id, ok := strings.CutPrefix(name, prefix); ok {
			ids = append(ids, id)
		}
	}
	// Match numeric primary-key ordering before callers paginate the accounts.
	slices.SortFunc(ids, func(a, b string) int {
		return cmp.Or(len(a)-len(b), strings.Compare(a, b))
	})
	return ids, nil
}

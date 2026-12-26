package caches

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	goredis "github.com/redis/go-redis/v9"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/redis"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/services"
)

func Index(r *web.Request) *web.Response {
	cfg := config.From(r).Cache
	catalog := services.CacheEntries(r)
	if name := r.URL.Query().Get("name"); name != "" {
		for _, entry := range catalog {
			if entry.Name == name && entry.Inspect && cfg.Store == "redis" {
				return instances(r, entry, cfg.Prefix)
			}
		}
		return web.Abort(403)
	}
	result := map[string]any{"store": cfg.Store, "prefix": cfg.Prefix, "items": catalog}
	if cfg.Store == "redis" {
		client := redis.Connection(r, cfg.RedisConnection)
		info, err := client.Info(r, "server", "memory", "stats", "clients").Result()
		if err != nil {
			return web.Fail(err)
		}
		for line := range strings.SplitSeq(info, "\r\n") {
			key, value, _ := strings.Cut(line, ":")
			switch key {
			case "redis_version", "used_memory", "maxmemory", "connected_clients", "keyspace_hits", "keyspace_misses":
				result[key] = value
			}
		}
	}
	return handlers.OK(result)
}

// Keys are logical names relative to this application's configured Redis prefix.
func target(r *web.Request) (services.CacheEntry, string, bool) {
	cfg := config.From(r).Cache
	key := r.URL.Query().Get("key")
	for _, entry := range services.CacheEntries(r) {
		if entry.Name != r.PathValue("name") {
			continue
		}
		prefix, wild := strings.CutSuffix(entry.Key, "*")
		if wild {
			if cfg.Store != "redis" || !strings.HasPrefix(key, prefix) || key == prefix {
				break
			}
		} else {
			if key != "" && key != entry.Key {
				break
			}
			key = entry.Key
		}
		return entry, key, true
	}
	return services.CacheEntry{}, "", false
}

const limit = 128 * 1024

func Show(r *web.Request) *web.Response {
	entry, key, ok := target(r)
	cfg := config.From(r).Cache
	if !ok || !entry.Read || cfg.Store != "redis" {
		return web.Abort(403)
	}
	client := redis.Connection(r, entry.Connection)
	k := cfg.Prefix + key
	kind, err := client.Type(r, k).Result()
	if err != nil {
		return web.Fail(err)
	}
	if kind == "none" {
		return handlers.Error(404, "缓存已过期或不存在")
	}
	if kind != "string" {
		return handlers.Error(422, "只支持查看文本和 JSON 缓存")
	}
	value, err := client.GetRange(r, k, 0, limit).Result()
	if err != nil {
		return web.Fail(err)
	}
	if len(value) > limit || !utf8.ValidString(value) {
		return handlers.Error(422, "仅支持不超过 128 KiB 的 UTF-8 缓存")
	}
	ttl, err := client.TTL(r, k).Result()
	if err != nil {
		return web.Fail(err)
	}
	if ttl == -2 {
		return handlers.Error(404, "缓存已过期或不存在")
	}
	if ttl > 0 {
		ttl /= time.Second
	}
	return handlers.OK(map[string]any{"key": key, "value": value, "json": json.Valid([]byte(value)), "ttl": int64(ttl)}).WithHeader("Cache-Control", "no-store")
}

// Compare and write in one operation so an expired or refreshed key is never overwritten.
var replace = redis.NewScript(`
if redis.call('get',KEYS[1]) ~= ARGV[1] then return 0 end
if ARGV[3] == '-1' then
	redis.call('set', KEYS[1], ARGV[2], 'KEEPTTL')
elseif ARGV[3] == '0' then
	redis.call('set', KEYS[1], ARGV[2])
else
	redis.call('set', KEYS[1], ARGV[2], 'EX', ARGV[3])
end
return 1`)

type input struct {
	Previous string `json:"previous"`
	Value    string `json:"value"`
	TTL      int    `json:"ttl"`
}

func Store(r *web.Request) *web.Response  { return write(r, true) }
func Update(r *web.Request) *web.Response { return write(r, false) }

func write(r *web.Request, create bool) *web.Response {
	entry, key, ok := target(r)
	cfg := config.From(r).Cache
	if !ok || !entry.Update || cfg.Store != "redis" {
		return web.Abort(403)
	}
	f, err := r.Bind[input]()
	if err != nil {
		return web.Fail(err)
	}
	if len(key) > 255 || len(f.Value) > limit || f.TTL < -1 || f.TTL > 31536000 || create && f.TTL == -1 {
		return handlers.Error(422, "请检查键名、缓存大小和过期时间")
	}
	client := redis.Connection(r, entry.Connection)
	k := cfg.Prefix + key
	action := "update"
	var before any
	if create {
		action = "store"
		ok, err = client.SetNX(r, k, f.Value, time.Duration(f.TTL)*time.Second).Result()
	} else {
		if json.Valid([]byte(f.Previous)) && !json.Valid([]byte(f.Value)) {
			return handlers.Error(422, "请输入有效的 JSON")
		}
		before = fingerprint(key, f.Previous)
		var n int
		n, err = replace.Run(r, client, []string{k}, f.Previous, f.Value, f.TTL).Int()
		ok = n == 1
	}
	if err != nil {
		return web.Fail(err)
	}
	if !ok {
		return handlers.Error(409, "缓存已变更，请刷新后重试")
	}
	after := fingerprint(key, f.Value)
	if f.TTL >= 0 {
		after["ttl"] = f.TTL
	}
	return handlers.Result(nil, services.Audit(r, r, "cache", action, 0, before, after))
}

// Record changes without copying cached data into operation logs.
func fingerprint(key, value string) map[string]any {
	return map[string]any{key: fmt.Sprintf("%x", sha256.Sum256([]byte(value)))}
}

func Destroy(r *web.Request) *web.Response {
	if r.PathValue("name") == "" {
		return clearAll(r)
	}
	entry, key, ok := target(r)
	if !ok || !entry.Clear {
		return web.Abort(403)
	}
	if err := cache.Forget(r, key); err != nil {
		return web.Fail(err)
	}
	return handlers.Result(nil, services.Audit(r, r, "cache", "destroy", 0, map[string]any{"key": key}, nil))
}

func clearAll(r *web.Request) *web.Response {
	if q := r.URL.Query(); q.Has("name") || q.Has("key") {
		return handlers.Error(422, "批量清理不接受缓存名称或键名")
	}
	cfg := config.From(r).Cache
	var groups []string
	for _, entry := range services.CacheEntries(r) {
		if !entry.Clear {
			continue
		}
		if prefix, pattern := strings.CutSuffix(entry.Key, "*"); pattern {
			if cfg.Store != "redis" {
				continue
			}
			if err := clearPrefix(r, redis.Connection(r, entry.Connection), cfg.Prefix+prefix); err != nil {
				return web.Fail(err)
			}
		} else if err := cache.Forget(r, entry.Key); err != nil {
			return web.Fail(err)
		}
		groups = append(groups, entry.Name)
	}
	return handlers.Result(nil, services.Audit(r, r, "cache", "destroy", 0, map[string]any{"groups": groups}, nil))
}

func clearPrefix(ctx context.Context, client redis.Client, prefix string) error {
	if cluster, ok := client.(*goredis.ClusterClient); ok {
		return cluster.ForEachMaster(ctx, func(ctx context.Context, node *goredis.Client) error {
			return clearPrefix(ctx, node, prefix)
		})
	}
	var cursor uint64
	for {
		keys, next, err := scan(ctx, client, prefix, cursor)
		if err != nil {
			return err
		}
		pipe := client.Pipeline()
		for _, key := range keys {
			pipe.Unlink(ctx, key)
		}
		if _, err := pipe.Exec(ctx); err != nil || next == 0 {
			return err
		}
		cursor = next
	}
}

var escapeGlob = strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`)

func scan(ctx context.Context, client redis.Client, prefix string, cursor uint64) ([]string, uint64, error) {
	// Like target, require a nonempty key after the literal prefix.
	return client.Scan(ctx, cursor, escapeGlob.Replace(prefix)+"?*", 100).Result()
}

// A scan cursor is an opaque uint64, so return it to JavaScript as a string.
func instances(r *web.Request, entry services.CacheEntry, prefix string) *web.Response {
	filter, err := r.Query[struct {
		Cursor uint64 `json:"cursor"`
	}]()
	if err != nil {
		return web.Fail(err)
	}
	client := redis.Connection(r, entry.Connection)
	match, pattern := strings.CutSuffix(prefix+entry.Key, "*")
	keys := []string{match}
	var cursor uint64
	if pattern {
		keys, cursor, err = scan(r, client, match, filter.Cursor)
		if err != nil {
			return web.Fail(err)
		}
	}
	ttls := make([]*redis.DurationCmd, len(keys))
	kinds := make([]*redis.StatusCmd, len(keys))
	_, err = client.Pipelined(r, func(pipe redis.Pipeliner) error {
		for i, k := range keys {
			ttls[i] = pipe.TTL(r, k)
			kinds[i] = pipe.Type(r, k)
		}
		return nil
	})
	if err != nil {
		return web.Fail(err)
	}
	items := make([]map[string]any, 0, len(keys))
	for i, k := range keys {
		ttl := ttls[i].Val()
		if ttl == -2 {
			continue
		}
		if ttl > 0 {
			ttl /= time.Second
		}
		items = append(items, map[string]any{"key": strings.TrimPrefix(k, prefix), "ttl": int64(ttl), "type": kinds[i].Val()})
	}
	return handlers.OK(map[string]any{"items": items, "cursor": strconv.FormatUint(cursor, 10)})
}

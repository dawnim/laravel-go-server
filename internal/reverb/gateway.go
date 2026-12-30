// Package reverb embeds the Pusher protocol gateway in the application's WS role.
package reverb

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/dawnim/laravel-go-server/internal/reverb/apps"
	"github.com/dawnim/laravel-go-server/internal/reverb/pubsub"
	"github.com/dawnim/laravel-go-server/internal/reverb/pusher"
	"github.com/dawnim/laravel-go-server/internal/reverb/server"
)

type Config struct {
	AppID, AppKey, AppSecret string
	AllowedOrigins           []string
	HandshakesPerSecond      int
	// The host owns the Redis client. Nil selects single-node delivery.
	Redis   *redis.Client
	Channel string
	Logger  *slog.Logger
	// ValidateSession verifies the live login and its ownership of the signed
	// channel name (e.g. admin.42) and non-secret member ID.
	ValidateSession func(ctx context.Context, channel, memberID string) bool
	PrivateChannel  func(ctx context.Context, channel, personal, memberID string) bool
}

type Gateway struct {
	handler         http.Handler
	channels        *pusher.ChannelManager
	registry        *pusher.Registry
	metrics         *pusher.Metrics
	driver          *pubsub.Driver
	validate        pusher.ValidateSession
	ready           atomic.Bool
	draining        atomic.Bool
	recheckInterval time.Duration
}

func New(cfg Config) (*Gateway, error) {
	if cfg.AppID == "" || cfg.AppKey == "" || cfg.AppSecret == "" {
		return nil, errors.New("reverb: application ID, key and secret are required")
	}
	if cfg.ValidateSession == nil {
		return nil, errors.New("reverb: session validation is required")
	}
	if cfg.Redis != nil && strings.TrimSpace(cfg.Channel) == "" {
		return nil, errors.New("reverb: a dedicated Redis channel is required")
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.HandshakesPerSecond <= 0 {
		cfg.HandshakesPerSecond = 1000
	}
	app := &apps.Application{
		ID: cfg.AppID, Key: cfg.AppKey, Secret: cfg.AppSecret,
		AllowedOrigins: cfg.AllowedOrigins, PingInterval: 30, ActivityTimeout: 30, MaxMessageSize: 10000,
		RateLimiting: &apps.RateLimiting{Enabled: true, MaxAttempts: 60, DecaySeconds: 60, TerminateOnLimit: true},
	}
	store := apps.NewManager([]*apps.Application{app})
	g := &Gateway{channels: pusher.NewChannelManager(), registry: pusher.NewRegistry(), metrics: &pusher.Metrics{}, recheckInterval: time.Minute}
	g.validate = func(ctx context.Context, channel, memberID string) bool {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return cfg.ValidateSession(ctx, channel, memberID)
	}
	g.registry.Metrics = g.metrics
	g.channels.PrivateChannel = cfg.PrivateChannel
	protocol := pusher.NewHandler(g.channels)
	protocol.ValidateSession = g.validate
	disp := &pusher.Dispatcher{Channels: g.channels, Metrics: g.metrics}
	ws := &server.WSServer{HandshakesPerSecond: cfg.HandshakesPerSecond, Apps: store, Channels: g.channels, Handler: protocol, Registry: g.registry, Log: cfg.Logger, Metrics: g.metrics}
	api := &server.HTTPServer{Apps: store, Channels: g.channels, Registry: g.registry, Dispatcher: disp, Log: cfg.Logger, AuthTimestampGrace: 60}
	if cfg.Redis != nil {
		g.driver = &pubsub.Driver{Client: cfg.Redis, Channel: cfg.Channel, Apps: store, Dispatcher: disp, Log: cfg.Logger}
		api.Publisher = g.driver
	}
	mux := http.NewServeMux()
	mux.Handle("GET /app/{key}", ws.HTTPHandler())
	internal := api.Mux()
	mux.Handle("GET /up", internal)
	mux.HandleFunc("/apps/", func(w http.ResponseWriter, r *http.Request) {
		// A public reverse proxy must route only /app/{key}. Never trust forwarded
		// client addresses here to authorize the private publishing endpoint.
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil || !(peer.Addr().Unmap().IsLoopback() || peer.Addr().Unmap().IsPrivate()) {
			http.NotFound(w, r)
			return
		}
		internal.ServeHTTP(w, r)
	})
	g.handler = mux
	return g, nil
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !g.ready.Load() || g.draining.Load() {
		http.Error(w, "reverb unavailable", http.StatusServiceUnavailable)
		return
	}
	g.handler.ServeHTTP(w, r)
}

func (g *Gateway) Run(ctx context.Context, addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return g.serve(ctx, ln)
}

func (g *Gateway) serve(ctx context.Context, ln net.Listener) error {
	// Keep the subscriber alive while sockets are being drained.
	life, cancel := context.WithCancel(context.WithoutCancel(ctx))
	var workers sync.WaitGroup
	defer func() { cancel(); workers.Wait() }()
	if g.driver == nil {
		g.ready.Store(true)
	} else {
		workers.Go(func() {
			g.driver.Run(life, func(ready bool) {
				if ready {
					g.channels.Recheck(life, g.validate, true)
				}
				g.ready.Store(ready)
			})
		})
	}
	workers.Go(func() {
		ticker := time.NewTicker(g.recheckInterval)
		defer ticker.Stop()
		for {
			select {
			case <-life.Done():
				return
			case <-ticker.C:
				g.channels.Recheck(life, g.validate, false)
			}
		}
	})
	srv := &http.Server{
		Handler:           g,
		BaseContext:       func(net.Listener) context.Context { return life },
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second,
	}
	stopped := make(chan error, 1)
	go func() { stopped <- srv.Serve(ln) }()
	var err error
	select {
	case err = <-stopped:
	case <-ctx.Done():
		g.draining.Store(true)
		// Allow in-flight HTTP reads to reach their own deadline before forcing closure.
		shutdown, stop := context.WithTimeout(context.Background(), srv.ReadTimeout+2*time.Second)
		err = srv.Shutdown(shutdown)
		stop()
		if err != nil {
			_ = srv.Close()
		}
		<-stopped
	}
	g.draining.Store(true)
	g.registry.Drain("Server is shutting down", 50*time.Millisecond)
	return err
}

type Stats struct {
	Ready           bool   `json:"ready"`
	Scaling         bool   `json:"scaling"`
	Connections     int    `json:"connections"`
	Subscriptions   int    `json:"subscriptions"`
	Handshakes      uint64 `json:"handshakes"`
	MessagesSent    uint64 `json:"messages_sent"`
	BytesSent       uint64 `json:"bytes_sent"`
	SlowConnections uint64 `json:"slow_connections"`
	PublishFailures uint64 `json:"publish_failures"`
}

func (g *Gateway) Stats() Stats {
	return Stats{
		Ready: g.ready.Load() && !g.draining.Load(), Scaling: g.driver != nil,
		Connections: g.registry.TotalOpen(), Subscriptions: g.channels.Count(),
		Handshakes: g.metrics.ConnectionsOpened.Load(), MessagesSent: g.metrics.MessagesSent.Load(),
		BytesSent: g.metrics.BytesSent.Load(), SlowConnections: g.metrics.SlowConnections.Load(),
		PublishFailures: g.metrics.PublishFailures.Load(),
	}
}

// SyncPresence keeps a per-process set. Steady heartbeats only extend its TTL.
func (g *Gateway) SyncPresence(ctx context.Context, key string, ttl time.Duration, reset bool) error {
	client := g.driver.Client
	full := reset
	if !reset {
		alive, err := client.Expire(ctx, key, ttl).Result()
		if err != nil {
			return err
		}
		full = !alive
	}
	joined, left := g.channels.PresenceDelta(full)
	if !reset && len(joined)+len(left) == 0 {
		return nil
	}
	_, err := client.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		if reset {
			pipe.Del(ctx, key)
		}
		if len(joined) > 0 {
			pipe.SAdd(ctx, key, joined)
		}
		if len(left) > 0 {
			pipe.SRem(ctx, key, left)
		}
		pipe.Expire(ctx, key, ttl)
		return nil
	})
	return err
}

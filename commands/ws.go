package commands

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"

	goredis "github.com/redis/go-redis/v9"
	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/redis"

	"github.com/dawnim/laravel-go-server/internal/reverb"
	"github.com/dawnim/laravel-go-server/services"
)

type WebSocket struct {
	Scaling        bool
	Channel        string
	UserSession    func(ctx context.Context, channel, member string) bool
	PrivateChannel func(ctx context.Context, channel, personal, memberID string) bool
}

func (*WebSocket) Name() string        { return "admin:ws" }
func (*WebSocket) Description() string { return "运行前后台共享实时网关" }

func (cmd *WebSocket) Run(ctx context.Context, c *console.Console) error {
	cfg := config.From(ctx).Reverb
	if len(cfg.Apps) != 1 {
		return errors.New("请配置 REVERB_APP_ID、REVERB_APP_KEY 和 REVERB_APP_SECRET")
	}
	app := cfg.Apps[0]
	settings := reverb.Config{
		AppID: app.ID, AppKey: app.Key, AppSecret: app.Secret, AllowedOrigins: app.AllowedOrigins,
		Channel:        cmd.Channel,
		PrivateChannel: cmd.PrivateChannel,
		ValidateSession: func(ctx context.Context, channel, member string) bool {
			if strings.HasPrefix(channel, "user.") && cmd.UserSession != nil {
				return cmd.UserSession(ctx, channel, member)
			}
			return services.ValidSession(ctx, channel, member)
		},
	}
	if cmd.Scaling {
		var ok bool
		settings.Redis, ok = redis.From(ctx).(*goredis.Client)
		if !ok {
			return errors.New("实时分发需要独立 Redis 连接")
		}
	}
	gateway, err := reverb.New(settings)
	if err != nil {
		return err
	}
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	c.Line("WebSocket " + addr)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if config.From(ctx).Cache.Store == "redis" || config.From(ctx).Queue.Default == "redis" {
		go services.PublishGateway(ctx, gateway)
	}
	return gateway.Run(ctx, addr)
}

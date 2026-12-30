package services

import (
	"context"
	"log/slog"

	"go.laravel.com/config"

	"github.com/dawnim/laravel-go-server/internal/reverb"
)

func Disconnect(ctx context.Context, member string) {
	cfg := config.From(ctx).Broadcasting
	if cfg.Connection != "reverb" {
		return
	}
	c := cfg.Connections["reverb"]
	if err := reverb.Terminate(ctx, c.URL, c.AppID, c.Key, c.Secret, member); err != nil {
		slog.WarnContext(ctx, "实时连接断开失败，网关复核时将移除该会话", "error", err)
	}
}

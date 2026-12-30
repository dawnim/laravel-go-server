package alerts

import (
	"context"
	"slices"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/services"
)

const mask = "••••••••"

func masked(c services.SecurityConfig) services.SecurityConfig {
	if c.WeCom != "" {
		c.WeCom = mask
	}
	if c.Feishu != "" {
		c.Feishu = mask
	}
	return c
}

func Rules(r *web.Request) *web.Response {
	cfg, err := services.SecuritySettings(r)
	return handlers.Result(masked(cfg), err)
}

func Save(r *web.Request) *web.Response {
	f, err := r.Bind[services.SecurityConfig]()
	if err != nil {
		return web.Fail(err)
	}
	err = services.ChangeDirectory(r, func(ctx context.Context) error {
		cfg, err := services.SecuritySettings(ctx)
		if err != nil {
			return err
		}
		before := masked(cfg)
		before.Rules = slices.Clone(cfg.Rules)
		if err = cfg.ApplyRules(f.Rules); err != nil {
			return err
		}
		cfg.Email = f.Email
		if f.WeCom != mask {
			cfg.WeCom = f.WeCom
		}
		if f.Feishu != mask {
			cfg.Feishu = f.Feishu
		}
		if err = cfg.Validate(); err != nil {
			return err
		}
		if err = services.SaveGroup(ctx, services.SecurityKey, db.NewJSON(cfg)); err != nil {
			return err
		}
		return services.Audit(ctx, r, "alerts", "rules", 0, before, masked(cfg))
	})
	if err != nil {
		return web.Fail(err)
	}
	return Rules(r)
}

func Preview(r *web.Request) *web.Response {
	f, err := r.Bind[struct {
		From  int64                   `json:"from"`
		Until int64                   `json:"until"`
		Rules []services.SecurityRule `json:"rules"`
	}]()
	if err != nil {
		return web.Fail(err)
	}
	if f.From <= 0 || f.Until <= f.From || f.Until-f.From > 7*86400 || f.Until > date.Now(r).Unix()+60 {
		return handlers.Error(422, "请选择不超过七天的历史时间范围")
	}
	cfg, err := services.SecuritySettings(r)
	if err != nil {
		return web.Fail(err)
	}
	if err = cfg.ApplyRules(f.Rules); err != nil {
		return web.Fail(err)
	}
	items, err := cfg.Evaluate(r, f.From, f.Until)
	if err != nil {
		return web.Fail(err)
	}
	return handlers.OK(map[string]any{"total": len(items), "items": items[:min(100, len(items))]})
}

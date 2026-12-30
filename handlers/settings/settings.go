package settings

import (
	"context"
	"unicode/utf8"

	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/services"
)

func Show(r *web.Request) *web.Response {
	current, err := services.Settings(r)
	if err != nil {
		return web.Fail(err)
	}
	cfg := config.From(r)
	return handlers.OK(map[string]any{"site": current, "mailer": cfg.Mail.Mailer, "from": cfg.Mail.FromAddress, "disk": cfg.Filesystems.Default, "direct_size": services.DirectUploadSize, "max_size": services.MaxUploadSize})
}

type Input struct {
	LogoID   int64  `json:"logo_id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	Logo     string `json:"logo"`
	Captcha  bool   `json:"captcha"`
}

func Update(r *web.Request) *web.Response {
	f, err := r.Bind[Input]()
	if err != nil {
		return web.Fail(err)
	}
	if f.Title == "" || utf8.RuneCountInString(f.Title) > 40 || utf8.RuneCountInString(f.Subtitle) > 100 || len(f.Logo) > 255 {
		return handlers.Error(422, "请检查系统名称和登录页说明的长度")
	}
	current := services.SiteSettings{Title: f.Title, Subtitle: f.Subtitle, Captcha: f.Captcha}
	err = services.ChangeDirectory(r, func(ctx context.Context) error {
		previous, err := services.ReadSettings(ctx)
		if err != nil {
			return err
		}
		current.Logo = previous.Logo
		if err := services.SetLogo(ctx, &current, f.Logo, f.LogoID); err != nil {
			return err
		}
		if err := services.SaveGroup(ctx, "site", db.NewJSON(current)); err != nil {
			return err
		}
		return services.Audit(ctx, r, "settings", "update", 0, previous, current)
	})
	if err != nil {
		return web.Fail(err)
	}
	return handlers.Result(current, cache.Forget(r, services.TempSettings))
}

package sessions

import (
	"context"
	"strings"

	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/model"
	"go.laravel.com/rate"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
	"github.com/dawnim/laravel-go-server/support/clientip"
)

type Login struct {
	Username  string `json:"username"`
	Password  string `json:"password"`
	Remember  bool   `json:"remember"`
	CaptchaID string `json:"captcha_id"`
	Captcha   string `json:"captcha"`
}

func (f *Login) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Username, rule.Required, rule.Max(64)), rule.Field(&f.Password, rule.Required, rule.Max(256)))
}

func Store(r *web.Request) *web.Response {
	f, err := r.Validate[Login]()
	if err != nil {
		return web.Fail(err)
	}
	key := services.TempLogin + r.IP() + ":" + strings.ToLower(f.Username)
	if _, err = rate.Attempt(r, key, rate.PerMinute(5)); err != nil {
		return web.Fail(err)
	}
	settings, err := services.Settings(r)
	if err != nil {
		return web.Fail(err)
	}
	if settings.Captcha {
		answer, ok, err := cache.Pull[string](r, services.TempCaptcha+f.CaptchaID)
		if err != nil {
			return web.Fail(err)
		}
		if !ok || answer != f.Captcha {
			return handlers.Error(422, "验证码错误或已过期")
		}
	}
	u, err := model.Query[models.AdminUser]().WhereEq("username", f.Username).First(r)
	if err != nil && !db.IsNotFound(err) {
		return web.Fail(err)
	}
	now := date.Now(r).Unix()
	entry := models.AdminLoginLog{Username: f.Username, UserID: u.ID, IP: clientip.IP(r), UserAgent: r.UserAgent(), CreatedAt: now, Status: 1, Message: "登录成功"}
	if u.Status != 1 || !hash.Check(f.Password, u.Password) {
		entry.Status = 2
		entry.Message = "账号或密码错误"
		if err := model.Create(r, &entry); err != nil {
			return web.Fail(err)
		}
		return handlers.Error(401, entry.Message)
	}
	token, err := db.TransactionValue(r, func(ctx context.Context) (string, error) {
		current, err := model.Query[models.AdminUser]().LockForUpdate().Find(ctx, u.ID)
		if err != nil {
			return "", err
		}
		if current.Password != u.Password || current.Status != 1 {
			return "", web.Errorf(401, "账号状态已变更")
		}
		if _, err = model.Query[models.AdminUser]().WhereEq("id", u.ID).Update(ctx, db.Values{"last_login_at": now}); err != nil {
			return "", err
		}
		if err := model.Create(ctx, &entry); err != nil {
			return "", err
		}
		return services.StartSession(ctx, u.ID, f.Remember)
	})
	if err != nil {
		return web.Fail(err)
	}
	if err := rate.Clear(r, key); err != nil {
		r.Report(err)
	}
	return handlers.OK(map[string]string{"token": token}).WithHeader("Cache-Control", "no-store")
}

func Destroy(r *web.Request) *web.Response {
	u := models.CurrentUser(r)
	return handlers.Result(nil, services.Revoke(r, u.ID, u.SessionID))
}

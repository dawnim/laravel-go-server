package password

import (
	"context"

	"go.laravel.com/hash"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

type Input struct {
	OldPassword string `json:"old_password"`
	Password    string `json:"password"`
}

func Update(r *web.Request) *web.Response {
	f, err := r.Bind[Input]()
	if err != nil {
		return web.Fail(err)
	}
	user := models.CurrentUser(r)
	if !hash.Check(f.OldPassword, user.Password) {
		return handlers.Error(422, "当前密码不正确")
	}
	if !models.ValidAdminPassword(f.Password) {
		return handlers.Error(422, "密码至少 6 个字符，最多 72 字节")
	}
	digest, err := hash.Make(r, f.Password)
	if err != nil {
		return web.Fail(err)
	}
	err = services.ChangeDirectory(r, func(ctx context.Context) error {
		current, err := model.Find[models.AdminUser](ctx, user.ID)
		if err != nil {
			return err
		}
		if current.Password != user.Password {
			return web.Errorf(409, "密码已变更，请重新登录")
		}
		current.Password = digest
		if err = model.Save(ctx, &current); err != nil {
			return err
		}
		if err = services.Revoke(ctx, user.ID, 0); err != nil {
			return err
		}
		return services.Audit(ctx, r, "password", "update", user.ID, nil, nil)
	})
	return handlers.Result(nil, err)
}

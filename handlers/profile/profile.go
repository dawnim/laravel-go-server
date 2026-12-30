package profile

import (
	"context"
	"unicode/utf8"

	laravel "go.laravel.com"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func Show(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	if user.DepartmentID > 0 {
		dept, err := model.Find[models.AdminDepartment](r, user.DepartmentID)
		if err != nil {
			return web.Fail(err)
		}
		user.Department = dept.Name
	}
	for _, menu := range laravel.ServicesOf[*services.Navigation](r).Business {
		for _, f := range menu.Fields {
			if user.FieldAccess == nil {
				user.FieldAccess = map[string][]string{}
			}
			actions := []string{}
			for _, action := range models.FieldActions {
				if menu.AllowField(user, f.Name, action) {
					actions = append(actions, action)
				}
			}
			user.FieldAccess[menu.Key+"."+f.Name] = actions
		}
	}
	return handlers.OK(user).WithHeader("Cache-Control", "no-store")
}

type Input struct {
	Name     validation.Sometimes[string]  `json:"name"`
	Gender   validation.Sometimes[int]     `json:"gender"`
	Email    validation.Sometimes[*string] `json:"email"`
	Phone    validation.Sometimes[*string] `json:"phone"`
	Bio      validation.Sometimes[*string] `json:"bio"`
	Avatar   validation.Sometimes[*string] `json:"avatar"`
	AvatarID validation.Sometimes[int64]   `json:"avatar_id"`
}

func Update(r *web.Request) *web.Response {
	f, err := r.Bind[Input]()
	if err != nil {
		return web.Fail(err)
	}
	if f.Name.Present && f.Name.Value == "" {
		return handlers.Error(422, "请输入姓名")
	}
	if f.Gender.Value < 0 || f.Gender.Value > 2 || utf8.RuneCountInString(f.Name.Value) > 50 ||
		len(handlers.Text(f.Phone)) > 32 || len(handlers.Text(f.Email)) > 255 || utf8.RuneCountInString(handlers.Text(f.Bio)) > 500 {
		return handlers.Error(422, "请检查个人资料的格式和长度")
	}
	user := models.CurrentUser(r)
	err = services.ChangeDirectory(r, func(ctx context.Context) error {
		current, err := model.Query[models.AdminUser]().LockForUpdate().Find(ctx, user.ID)
		if err != nil {
			return err
		}
		before := current
		handlers.Default(&f.Name, current.Name)
		handlers.Default(&f.Gender, current.Gender)
		handlers.Default(&f.Email, &current.Email)
		handlers.Default(&f.Phone, &current.Phone)
		handlers.Default(&f.Bio, &current.Bio)
		current.Name, current.Gender = f.Name.Value, f.Gender.Value
		current.Email, current.Phone, current.Bio = handlers.Text(f.Email), handlers.Text(f.Phone), handlers.Text(f.Bio)
		if f.Avatar.Present || f.AvatarID.Present {
			if err := services.SetAvatar(ctx, &current, handlers.Text(f.Avatar), f.AvatarID.Value); err != nil {
				return err
			}
		}
		if err := model.Save(ctx, &current); err != nil {
			return err
		}
		return services.Audit(ctx, r, "profile", "update", user.ID, before, current)
	})
	return handlers.Result(nil, err)
}

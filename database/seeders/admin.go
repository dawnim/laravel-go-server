package seeders

import (
	"context"
	"errors"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/model"

	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func Defaults(env *config.Env) laravel.Seeder {
	return laravel.Seeder{Name: "admin:defaults", Run: func(ctx context.Context) error {
		return services.ChangeDirectory(ctx, func(ctx context.Context) error {
			if err := seedAdministrator(ctx, env); err != nil {
				return err
			}
			if err := seedEntry(ctx, "technology", &models.AdminDepartment{Name: "技术部", Code: "technology", Sort: 100, Status: 1}); err != nil {
				return err
			}
			if err := seedEntry(ctx, "engineer", &models.AdminPosition{Name: "工程师", Code: "engineer", Sort: 100, Status: 1}); err != nil {
				return err
			}
			menus, err := services.Menus(ctx)
			if err != nil {
				return err
			}
			var keys []string
			for _, permission := range services.Permissions(menus) {
				if len(permission.Children) == 0 {
					keys = append(keys, permission.Key)
				}
				for _, action := range permission.Children {
					keys = append(keys, action.Key)
				}
			}
			return seedEntry(ctx, "test", &models.AdminRole{Code: "test", Name: "测试", Sort: 100, Status: 1, Level: 100, Scope: "all", Permissions: db.NewJSON(keys), DepartmentIDs: db.NewJSON([]int64{})})
		})
	}}
}

func seedEntry[T any](ctx context.Context, code string, entry *T) error {
	exists, err := model.Query[T]().WhereEq("code", code).Exists(ctx)
	if err != nil || exists {
		return err
	}
	return model.Create(ctx, entry)
}

func seedAdministrator(ctx context.Context, env *config.Env) error {
	exists, err := model.Query[models.AdminUser]().WhereEq("super_admin", true).Exists(ctx)
	if err != nil || exists {
		return err
	}
	username := strings.TrimSpace(env.String("ADMIN_USERNAME", "admin"))
	password := env.String("ADMIN_PASSWORD")
	if username == "" || len(username) > 64 || !models.ValidAdminPassword(password) {
		return errors.New("请配置 ADMIN_USERNAME 和 ADMIN_PASSWORD（至少 6 个字符，最多 72 字节）")
	}
	taken, err := model.Query[models.AdminUser]().WhereEq("username", username).Exists(ctx)
	if err != nil {
		return err
	}
	if taken {
		return errors.New("管理员账号已存在，不能自动提升权限")
	}
	digest, err := hash.Make(ctx, password)
	if err != nil {
		return err
	}
	return model.Create(ctx, &models.AdminUser{Username: username, Name: "系统管理员", HomePath: "/dashboard", Password: digest, SuperAdmin: true, Status: 1, RoleIDs: db.NewJSON([]int64{}), PositionIDs: db.NewJSON([]int64{})})
}

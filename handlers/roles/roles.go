package roles

import (
	"context"
	"slices"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
)

type Input struct {
	Level         validation.Sometimes[int]      `json:"level"`
	Name          validation.Sometimes[string]   `json:"name"`
	Code          validation.Sometimes[string]   `json:"code"`
	Remark        validation.Sometimes[*string]  `json:"remark"`
	Sort          validation.Sometimes[int]      `json:"sort"`
	Status        validation.Sometimes[int]      `json:"status"`
	Scope         validation.Sometimes[string]   `json:"scope"`
	Permissions   validation.Sometimes[[]string] `json:"permissions"`
	DepartmentIDs validation.Sometimes[[]int64]  `json:"department_ids"`
}

func Index(r *web.Request) *web.Response {
	f, err := r.Query[handlers.Filters]()
	if err != nil {
		return web.Fail(err)
	}
	q := handlers.Sort(model.Query[models.AdminRole](), f, "created_at", "level").OrderBy("sort").OrderByDesc("id")
	page, err := handlers.List(r, q, f, "name", "code")
	me := models.CurrentUser(r)
	for i, role := range page.Items {
		page.Items[i].ReadOnly = !me.MayGrant(role)
	}
	return handlers.Result(page, err)
}

func Show(r *web.Request) *web.Response   { return handlers.Show[models.AdminRole](r) }
func Store(r *web.Request) *web.Response  { return save(r) }
func Update(r *web.Request) *web.Response { return save(r) }

func save(r *web.Request) *web.Response {
	return handlers.Save(r, "roles", func(ctx context.Context, item *models.AdminRole) error {
		f, err := r.Bind[Input]()
		if err != nil {
			return err
		}
		if r.Method == "PATCH" {
			handlers.Default(&f.Name, item.Name)
			handlers.Default(&f.Level, item.Level)
			handlers.Default(&f.Code, item.Code)
			handlers.Default(&f.Remark, &item.Remark)
			handlers.Default(&f.Sort, item.Sort)
			handlers.Default(&f.Status, item.Status)
			handlers.Default(&f.Scope, item.Scope)
			handlers.Default(&f.Permissions, item.Permissions.V)
			handlers.Default(&f.DepartmentIDs, item.DepartmentIDs.V)
		} else {
			handlers.Default(&f.Status, 1)
			handlers.Default(&f.Level, 100)
			handlers.Default(&f.Scope, "self")
		}
		if err := handlers.CheckEntry[models.AdminRole](ctx, item.ID, f.Name.Value, f.Code.Value, f.Status.Value); err != nil {
			return err
		}

		me := models.CurrentUser(r)
		if item.ID != 0 && !me.MayGrant(*item) {
			return web.Errorf(403, "无权修改该角色")
		}
		if !slices.Contains([]string{"all", "department", "tree", "self", "custom"}, f.Scope.Value) {
			return web.Errorf(422, "数据范围无效")
		}
		if f.Scope.Value != "custom" {
			f.DepartmentIDs.Value = nil
		} else if len(f.DepartmentIDs.Value) == 0 {
			return web.Errorf(422, "请选择部门")
		}
		if err := models.CheckIDs[models.AdminDepartment](ctx, f.DepartmentIDs.Value); err != nil {
			return err
		}
		if f.Level.Value < 1 || f.Level.Value > 999 {
			return web.Errorf(422, "角色级别应在 1 至 999 之间")
		}
		scope := item.Scope
		if item.ID == 0 {
			scope = "self"
		}
		changed := !slices.Equal(item.Permissions.V, f.Permissions.Value)
		if !me.Can("admin.roles.permissions") && (scope != f.Scope.Value || !slices.Equal(item.DepartmentIDs.V, f.DepartmentIDs.Value) || changed) {
			return web.Errorf(403, "无权修改角色授权")
		}
		item.Level = f.Level.Value
		item.Scope = f.Scope.Value
		item.Permissions = db.NewJSON(f.Permissions.Value)
		item.DepartmentIDs = db.NewJSON(f.DepartmentIDs.Value)
		if !me.MayGrant(*item) {
			return web.Errorf(403, "不能授予超出自身范围的权限")
		}
		item.Name, item.Code, item.Sort, item.Status, item.Remark = f.Name.Value, f.Code.Value, f.Sort.Value, f.Status.Value, handlers.Text(f.Remark)
		return nil
	}, func(item models.AdminRole) int64 { return item.ID })
}

func Destroy(r *web.Request) *web.Response {
	return handlers.Destroy(r, "roles", func(ctx context.Context, item models.AdminRole) error {
		if !models.CurrentUser(r).MayGrant(item) {
			return web.Errorf(403, "无权删除该角色")
		}
		return handlers.InUse(model.Query[models.AdminUser]().WhereJSONContains("role_ids", item.ID).Exists(ctx))
	})
}

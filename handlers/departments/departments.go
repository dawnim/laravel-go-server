package departments

import (
	"context"
	"slices"

	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
)

type Input struct {
	Name     validation.Sometimes[string]  `json:"name"`
	Code     validation.Sometimes[string]  `json:"code"`
	Remark   validation.Sometimes[*string] `json:"remark"`
	Sort     validation.Sometimes[int]     `json:"sort"`
	Status   validation.Sometimes[int]     `json:"status"`
	ParentID validation.Sometimes[int64]   `json:"parent_id"`
	Leader   validation.Sometimes[*string] `json:"leader"`
}

func Index(r *web.Request) *web.Response {
	f, err := r.Query[handlers.Filters]()
	if err != nil {
		return web.Fail(err)
	}
	q := handlers.Sort(model.Query[models.AdminDepartment](), f, "created_at").OrderBy("sort").OrderByDesc("id")
	return handlers.Result(handlers.ListOptions(r, q, f, "name", "code"))
}

func Show(r *web.Request) *web.Response   { return handlers.Show[models.AdminDepartment](r) }
func Store(r *web.Request) *web.Response  { return save(r) }
func Update(r *web.Request) *web.Response { return save(r) }

func save(r *web.Request) *web.Response {
	return handlers.Save(r, "departments", func(ctx context.Context, item *models.AdminDepartment) error {
		f, err := r.Bind[Input]()
		if err != nil {
			return err
		}
		if r.Method == "PATCH" {
			handlers.Default(&f.Name, item.Name)
			handlers.Default(&f.Code, item.Code)
			handlers.Default(&f.Remark, &item.Remark)
			handlers.Default(&f.Sort, item.Sort)
			handlers.Default(&f.Status, item.Status)
			handlers.Default(&f.ParentID, item.ParentID)
			handlers.Default(&f.Leader, &item.Leader)
		} else {
			handlers.Default(&f.Status, 1)
		}
		if err := handlers.CheckEntry[models.AdminDepartment](ctx, item.ID, f.Name.Value, f.Code.Value, f.Status.Value); err != nil {
			return err
		}

		if f.ParentID.Value > 0 {
			if err := models.CheckIDs[models.AdminDepartment](ctx, []int64{f.ParentID.Value}); err != nil {
				return err
			}
			if item.ID != 0 {
				all, err := model.Query[models.AdminDepartment]().Get(ctx)
				if err != nil {
					return err
				}
				if slices.Contains(models.Descendants(all, item.ID), f.ParentID.Value) {
					return web.Errorf(422, "不能选择本部门或下级部门为上级")
				}
			}
		}
		item.Leader, item.ParentID = handlers.Text(f.Leader), f.ParentID.Value
		item.Name, item.Code, item.Sort, item.Status, item.Remark = f.Name.Value, f.Code.Value, f.Sort.Value, f.Status.Value, handlers.Text(f.Remark)
		return nil
	}, func(item models.AdminDepartment) int64 { return item.ID })
}

func Destroy(r *web.Request) *web.Response {
	return handlers.Destroy(r, "departments", func(ctx context.Context, item models.AdminDepartment) error {
		if err := handlers.InUse(model.Query[models.AdminDepartment]().WhereEq("parent_id", item.ID).Exists(ctx)); err != nil {
			return err
		}
		if err := handlers.InUse(model.Query[models.AdminRole]().WhereJSONContains("department_ids", item.ID).Exists(ctx)); err != nil {
			return err
		}
		return handlers.InUse(model.Query[models.AdminUser]().WhereEq("department_id", item.ID).Exists(ctx))
	})
}

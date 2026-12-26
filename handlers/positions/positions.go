package positions

import (
	"context"

	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
)

type Input struct {
	Name   validation.Sometimes[string]  `json:"name"`
	Code   validation.Sometimes[string]  `json:"code"`
	Remark validation.Sometimes[*string] `json:"remark"`
	Sort   validation.Sometimes[int]     `json:"sort"`
	Status validation.Sometimes[int]     `json:"status"`
}

func Index(r *web.Request) *web.Response {
	f, err := r.Query[handlers.Filters]()
	if err != nil {
		return web.Fail(err)
	}
	q := handlers.Sort(model.Query[models.AdminPosition](), f, "created_at").OrderBy("sort").OrderByDesc("id")
	return handlers.Result(handlers.List(r, q, f, "name", "code"))
}

func Show(r *web.Request) *web.Response   { return handlers.Show[models.AdminPosition](r) }
func Store(r *web.Request) *web.Response  { return save(r) }
func Update(r *web.Request) *web.Response { return save(r) }

func save(r *web.Request) *web.Response {
	return handlers.Save(r, "positions", func(ctx context.Context, item *models.AdminPosition) error {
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
		} else {
			handlers.Default(&f.Status, 1)
		}
		if err := handlers.CheckEntry[models.AdminPosition](ctx, item.ID, f.Name.Value, f.Code.Value, f.Status.Value); err != nil {
			return err
		}

		item.Name, item.Code, item.Sort, item.Status, item.Remark = f.Name.Value, f.Code.Value, f.Sort.Value, f.Status.Value, handlers.Text(f.Remark)
		return nil
	}, func(item models.AdminPosition) int64 { return item.ID })
}

func Destroy(r *web.Request) *web.Response {
	return handlers.Destroy(r, "positions", func(ctx context.Context, item models.AdminPosition) error {
		return handlers.InUse(model.Query[models.AdminUser]().WhereJSONContains("position_ids", item.ID).Exists(ctx))
	})
}

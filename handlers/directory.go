package handlers

import (
	"context"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/services"
)

func Show[T any](r *web.Request) *web.Response {
	id, err := ID(r)
	if err != nil {
		return web.Fail(err)
	}
	return Result(model.Find[T](r, id))
}

func Save[T any](r *web.Request, resource string, apply func(context.Context, *T) error, primary func(T) int64, created ...func(context.Context, *T) error) *web.Response {
	var item T
	err := change(r, resource, func(ctx context.Context) error {
		var before any
		action := "store"
		if r.Method != "POST" {
			id, err := ID(r)
			if err != nil {
				return err
			}
			item, err = model.Query[T]().LockForUpdate().Find(ctx, id)
			if err != nil {
				return err
			}
			before = item
			action = "update"
		}
		if err := apply(ctx, &item); err != nil {
			return err
		}
		if before == nil {
			if err := model.Create(ctx, &item); err != nil {
				return err
			}
			for _, hook := range created {
				if err := hook(ctx, &item); err != nil {
					return err
				}
			}
		} else if err := model.Save(ctx, &item); err != nil {
			return err
		}
		return services.Audit(ctx, r, resource, action, primary(item), before, item)
	})
	return Result(item, err)
}

func RecordIDs(r *web.Request) ([]int64, error) {
	raw := r.PathValue("id")
	if raw == "" {
		raw = r.URL.Query().Get("ids")
	}
	values := strings.Split(raw, ",")
	if raw == "" || len(values) > 100 {
		return nil, web.Errorf(422, "请指定 1 至 100 条记录")
	}
	ids := make([]int64, len(values))
	for i, value := range values {
		id, err := strconv.ParseInt(value, 10, 64)
		if err != nil || id <= 0 {
			return nil, web.Errorf(422, "记录编号无效")
		}
		ids[i] = id
	}
	return ids, nil
}

func Destroy[T any](r *web.Request, resource string, check func(context.Context, T) error) *web.Response {
	ids, err := RecordIDs(r)
	if err != nil {
		return web.Fail(err)
	}
	err = change(r, resource, func(ctx context.Context) error {
		for _, id := range ids {
			item, err := model.Query[T]().LockForUpdate().Find(ctx, id)
			if err != nil {
				return err
			}
			if check != nil {
				if err = check(ctx, item); err != nil {
					return err
				}
			}
			if err = model.Delete(ctx, &item); err != nil {
				return err
			}
			if err = services.Audit(ctx, r, resource, "destroy", id, item, nil); err != nil {
				return err
			}
		}
		return nil
	})
	return Result(nil, err)
}

func CheckEntry[T any](ctx context.Context, id int64, name, code string, status int) error {
	if name == "" || code == "" || status < 1 || status > 2 {
		return web.Errorf(422, "请输入名称、编码并选择有效状态")
	}
	exists, err := model.Query[T]().WhereEq("code", code).WhereNe("id", id).Exists(ctx)
	if err != nil {
		return err
	}
	if exists {
		return web.Errorf(422, "编码已存在")
	}
	return nil
}

func InUse(used bool, err error) error {
	if err != nil {
		return err
	}
	if used {
		return web.Errorf(409, "该记录仍在使用中，请先解除关联")
	}
	return nil
}

func Default[T any](field *validation.Sometimes[T], value T) {
	if !field.Present {
		field.Value = value
	}
}

// Text maps an explicitly cleared form field to its empty string value.
func Text(field validation.Sometimes[*string]) string {
	if field.Value == nil {
		return ""
	}
	return *field.Value
}

func change(ctx context.Context, resource string, apply func(context.Context) error) error {
	if strings.HasPrefix(resource, "app.") {
		return db.Transaction(ctx, apply)
	}
	return services.ChangeDirectory(ctx, apply)
}

package attachmentcategories

import (
	"context"
	"strings"
	"unicode/utf8"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

type Input struct {
	Name     string                      `json:"name"`
	ParentID validation.Sometimes[int64] `json:"parent_id"`
	Sort     validation.Sometimes[int]   `json:"sort"`
}

type Summary struct {
	Items         []models.AdminAttachmentCategory `json:"items"`
	Total         int                              `json:"total"`
	Uncategorized int                              `json:"uncategorized"`
}

func Index(r *web.Request, owner services.Owner) *web.Response {
	return handlers.Result(Categories(r, owner, r.URL.Query().Get("options") != "true"))
}

func Categories(r *web.Request, owner services.Owner, counts bool) (*Summary, error) {
	items, err := owner.Categories().OrderBy("sort").OrderBy("id").Get(r)
	if err != nil {
		return nil, err
	}
	result := &Summary{Items: items}
	if !counts {
		return result, nil
	}
	rows, err := owner.BrowseLibrary(r).Select("owner_type", "category_id").SelectRaw("COUNT(*) AS total").
		GroupBy("owner_type", "category_id").Get[struct {
		OwnerType  string
		CategoryID int64
		Total      int
	}](r)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]int, len(rows))
	for _, row := range rows {
		result.Total += row.Total
		if row.OwnerType != owner.Type || row.CategoryID == 0 {
			result.Uncategorized += row.Total
		} else {
			byID[row.CategoryID] = row.Total
		}
	}
	for i, item := range items {
		items[i].Count = byID[item.ID]
	}
	return result, nil
}

func Store(r *web.Request, owner services.Owner) *web.Response {
	return save(r, owner, 0)
}

func Update(r *web.Request, owner services.Owner) *web.Response {
	id, err := handlers.ID(r)
	if err != nil {
		return web.Fail(err)
	}
	return save(r, owner, id)
}

func save(r *web.Request, owner services.Owner, id int64) *web.Response {
	in, err := r.Bind[Input]()
	if err != nil {
		return web.Fail(err)
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > 80 {
		return handlers.Error(422, "分类名称应为 1 至 80 个字符")
	}
	item := models.AdminAttachmentCategory{OwnerType: owner.Type, UserID: owner.ID, Sort: 100}
	err = db.Transaction(r, func(ctx context.Context) error {
		action := "store"
		write := model.Create[models.AdminAttachmentCategory]
		var before any
		if id > 0 {
			current, err := owner.Categories().LockForUpdate().Find(ctx, id)
			if err != nil {
				return err
			}
			before, action = current, "update"
			write = model.Save[models.AdminAttachmentCategory]
			item = current
		}
		handlers.Default(&in.ParentID, item.ParentID)
		handlers.Default(&in.Sort, item.Sort)
		item.Name, item.ParentID, item.Sort = name, in.ParentID.Value, in.Sort.Value
		// 锁住同一附件库中的上级链，避免并发移动形成循环。
		for parent := item.ParentID; parent != 0; {
			if parent == id {
				return web.Errorf(422, "不能选择本分类或下级分类为上级")
			}
			row, err := owner.Categories().LockForUpdate().Find(ctx, parent)
			if err != nil {
				return err
			}
			parent = row.ParentID
		}
		taken, err := owner.Categories().WhereNe("id", id).WhereEq("name", name).Exists(ctx)
		if err != nil {
			return err
		}
		if taken {
			return web.Errorf(422, "已存在同名分类")
		}
		if err := write(ctx, &item); err != nil {
			return err
		}
		if owner.Type == "admin" {
			return services.Audit(ctx, r, "attachment-categories", action, item.ID, before, item)
		}
		return nil
	})
	return handlers.Result(item, err)
}

func Destroy(r *web.Request, owner services.Owner) *web.Response {
	id, err := handlers.ID(r)
	if err != nil {
		return web.Fail(err)
	}
	err = db.Transaction(r, func(ctx context.Context) error {
		current, err := owner.Categories().LockForUpdate().Find(ctx, id)
		if err != nil {
			return err
		}
		if err := handlers.InUse(owner.Categories().WhereEq("parent_id", id).Exists(ctx)); err != nil {
			return err
		}
		if _, err := services.Library(owner.Type, owner.ID).WhereEq("category_id", id).Update(ctx, db.Values{"category_id": 0, "updated_at": date.Now(ctx).Unix()}); err != nil {
			return err
		}
		if err := model.Delete(ctx, &current); err != nil {
			return err
		}
		if owner.Type == "admin" {
			return services.Audit(ctx, r, "attachment-categories", "destroy", id, current, nil)
		}
		return nil
	})
	return handlers.Result(nil, err)
}

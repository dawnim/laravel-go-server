package services

import (
	"context"
	"slices"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/models"
)

// SyncReferences runs inside the caller's transaction. Only the shared admin or private user library
// and references already attached to this record may supply a file.
func (o Owner) SyncReferences(ctx context.Context, scope string, oldIDs, ids []int64, images bool) ([]int64, error) {
	result := make([]int64, 0, len(ids))
	if len(oldIDs)+len(ids) == 0 {
		return result, nil
	}
	rows, err := model.Query[models.AdminAttachment]().WhereEq("owner_type", o.Type).WhereEqIf(o.Type != "admin", "user_id", o.ID).
		WhereIn("id", slices.Concat(oldIDs, ids)).OrderBy("id").LockForUpdate().Get(ctx)
	if err != nil {
		return nil, err
	}
	if images {
		if err := LoadFiles(ctx, rows); err != nil {
			return nil, err
		}
	}
	sources := make(map[int64]models.AdminAttachment, len(rows))
	refs := make(map[int64]int64)
	for _, a := range rows {
		if a.Scope == scope && slices.Contains(oldIDs, a.ID) {
			refs[a.FileID] = a.ID
		} else if a.Scope != "library" {
			continue
		}
		sources[a.ID] = a
	}
	for _, id := range ids {
		a, ok := sources[id]
		if !ok {
			return nil, web.Errorf(422, "请从自己的附件库中选择文件")
		}
		if images && !slices.Contains(ImageTypes, a.Mime) {
			return nil, web.Errorf(422, "仅支持常规图片")
		}
		if refs[a.FileID] == 0 {
			a.ID, a.Scope, a.CategoryID = 0, scope, 0
			if err := model.Create(ctx, &a); err != nil {
				return nil, err
			}
			refs[a.FileID] = a.ID
		}
		result = append(result, refs[a.FileID])
	}
	for _, id := range oldIDs {
		if slices.Contains(result, id) {
			continue
		}
		a := sources[id]
		if a.ID == 0 || a.Scope != scope {
			continue
		}
		if err := removeReference(ctx, &a); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func removeReference(ctx context.Context, ref *models.AdminAttachment) error {
	if err := model.Delete(ctx, ref); err != nil {
		return err
	}
	_, err := orphanFiles().WhereEq("id", ref.FileID).Update(ctx, db.Values{"unreferenced_at": date.Now(ctx).Unix()})
	return err
}

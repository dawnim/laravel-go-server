package models

import (
	"context"
	"slices"

	"go.laravel.com/model"
	"go.laravel.com/web"
)

func (u *AdminUser) MayGrant(role AdminRole) bool {
	if u.SuperAdmin {
		return true
	}
	if role.Level <= u.Level || (role.ID != 0 && slices.Contains(u.RoleIDs.V, role.ID)) {
		return false
	}
	for _, key := range role.Permissions.V {
		if !u.MayGrantPermission(key) {
			return false
		}
	}
	return true
}

func (u *AdminUser) MayGrantPermission(key string) bool {
	return u.SuperAdmin || slices.ContainsFunc(u.Grants, func(r AdminRole) bool {
		return r.Scope == "all" && slices.Contains(r.Permissions.V, key)
	})
}

func CheckIDs[T any](ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	total, err := model.Query[T]().WhereIn("id", ids).Count(ctx)
	if err != nil {
		return err
	}
	if total != len(ids) {
		return web.Errorf(422, "所选记录包含无效或重复项目")
	}
	return nil
}

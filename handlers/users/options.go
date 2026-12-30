package users

import (
	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
)

type option struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	Status      int      `json:"status"`
	Permissions []string `json:"permissions,omitempty" db:"-"`
}

type department struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	ParentID int64  `json:"parent_id"`
}

func Options(r *web.Request) *web.Response {
	me := models.CurrentUser(r)
	params, err := r.Query[struct {
		Action string `json:"action"`
		UserID int64  `json:"user_id"`
	}]()
	if err != nil {
		return web.Fail(err)
	}
	action := "admin.users.store"
	if params.UserID > 0 || params.Action == "update" || !me.Can(action) {
		action = "admin.users.update"
	}
	if !me.Can(action) {
		return web.Abort(403)
	}
	var current models.AdminUser
	if params.UserID > 0 {
		visible, err := me.VisibleUsers(r, action)
		if err != nil {
			return web.Fail(err)
		}
		current, err = visible.Find(r, params.UserID)
		if err != nil {
			return web.Fail(err)
		}
	}
	q, unassigned, err := me.AssignableDepartments(r, action)
	if err != nil {
		return web.Fail(err)
	}
	departments, err := q.OrderBy("sort").OrderByDesc("id").Select("id", "name", "parent_id").Get[department](r)
	if err != nil {
		return web.Fail(err)
	}
	roles, err := choicesFor[models.AdminRole](current.RoleIDs.V).Get(r)
	if err != nil {
		return web.Fail(err)
	}
	choices := []option{}
	for _, role := range roles {
		if me.MayGrant(role) {
			choices = append(choices, option{ID: role.ID, Name: role.Name, Status: role.Status, Permissions: role.Permissions.V})
		}
	}
	positions, err := choicesFor[models.AdminPosition](current.PositionIDs.V).Select("id", "name", "status").Get[option](r)
	return handlers.Result(map[string]any{"roles": choices, "positions": positions,
		"departments": departments, "unassigned": unassigned}, err)
}

// 保留当前账号已经绑定的停用项，用于回显名称。
func choicesFor[T any](selected []int64) *model.Builder[T] {
	q := model.Query[T]().WhereEq("status", 1)
	if len(selected) > 0 {
		q = q.OrWhereGroup(func(group *model.Builder[T]) *model.Builder[T] {
			return group.WhereIn("id", selected)
		})
	}
	return q.OrderBy("sort").OrderBy("id")
}

package users

import (
	"context"
	"slices"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/hash"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/events"
	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

type Input struct {
	Username     validation.Sometimes[string]  `json:"username"`
	Name         validation.Sometimes[string]  `json:"name"`
	Password     string                        `json:"password"`
	Email        validation.Sometimes[*string] `json:"email"`
	Phone        validation.Sometimes[*string] `json:"phone"`
	Avatar       validation.Sometimes[*string] `json:"avatar"`
	AvatarID     int64                         `json:"avatar_id"`
	HomePath     validation.Sometimes[string]  `json:"home_path"`
	Gender       validation.Sometimes[int]     `json:"gender"`
	Remark       validation.Sometimes[*string] `json:"remark"`
	DepartmentID validation.Sometimes[int64]   `json:"department_id"`
	RoleIDs      validation.Sometimes[[]int64] `json:"role_ids"`
	PositionIDs  validation.Sometimes[[]int64] `json:"position_ids"`
	Status       validation.Sometimes[int]     `json:"status"`
}

func Index(r *web.Request) *web.Response {
	f, err := r.Query[handlers.Filters]()
	if err != nil {
		return web.Fail(err)
	}
	q, err := models.CurrentUser(r).VisibleUsers(r, "admin.users.index")
	if err != nil {
		return web.Fail(err)
	}
	if f.DepartmentID > 0 {
		rows, err := model.Query[models.AdminDepartment]().Get(r)
		if err != nil {
			return web.Fail(err)
		}
		q = q.WhereIn("department_id", models.Descendants(rows, f.DepartmentID))
	}
	page, err := handlers.List(r, handlers.Sort(q, f, "last_login_at", "created_at").OrderByDesc("id"), f, "username", "name", "phone", "email")
	if err != nil {
		return web.Fail(err)
	}
	if err = describe(r, page.Items); err != nil {
		return web.Fail(err)
	}
	return handlers.OK(page)
}

func describe(ctx context.Context, users []models.AdminUser) error {
	if len(users) == 0 {
		return nil
	}
	var roleIDs, deptIDs []int64
	for _, u := range users {
		roleIDs = append(roleIDs, u.RoleIDs.V...)
		deptIDs = append(deptIDs, u.DepartmentID)
	}
	roles, err := model.Query[models.AdminRole]().FindMany(ctx, roleIDs)
	if err != nil {
		return err
	}
	departments, err := model.Query[models.AdminDepartment]().FindMany(ctx, deptIDs)
	if err != nil {
		return err
	}
	me := models.CurrentUser(ctx)
	grants, depts := map[int64]models.AdminRole{}, map[int64]string{}
	for _, role := range roles {
		grants[role.ID] = role
	}
	for _, dept := range departments {
		depts[dept.ID] = dept.Name
	}
	for i, u := range users {
		users[i].Department = depts[u.DepartmentID]
		users[i].ReadOnly = u.SuperAdmin || u.ID == me.ID
		for _, id := range u.RoleIDs.V {
			role := grants[id]
			users[i].Roles = append(users[i].Roles, role.Name)
			if !me.MayGrant(role) {
				users[i].ReadOnly = true
			}
		}
	}
	return nil
}

func Show(r *web.Request) *web.Response {
	id, err := handlers.ID(r)
	if err != nil {
		return web.Fail(err)
	}
	q, err := models.CurrentUser(r).VisibleUsers(r, "admin.users.index")
	if err != nil {
		return web.Fail(err)
	}
	return handlers.Result(q.Find(r, id))
}

func Store(r *web.Request) *web.Response  { return save(r) }
func Update(r *web.Request) *web.Response { return save(r) }

func save(r *web.Request) *web.Response {
	var newAvatarID int64
	return handlers.Save(r, "users", func(ctx context.Context, u *models.AdminUser) error {
		me := models.CurrentUser(r)
		key := "admin.users.store"
		if u.ID != 0 {
			key = "admin.users.update"
			if err := mayChange(ctx, me, *u, key); err != nil {
				return err
			}
		}
		f, err := r.Bind[Input]()
		if err != nil {
			return err
		}
		if r.Method == "PATCH" {
			handlers.Default(&f.Username, u.Username)
			handlers.Default(&f.Name, u.Name)
			handlers.Default(&f.Email, &u.Email)
			handlers.Default(&f.Phone, &u.Phone)
			handlers.Default(&f.Avatar, &u.Avatar)
			handlers.Default(&f.HomePath, u.HomePath)
			handlers.Default(&f.Gender, u.Gender)
			handlers.Default(&f.Remark, &u.Remark)
			handlers.Default(&f.DepartmentID, u.DepartmentID)
			handlers.Default(&f.RoleIDs, u.RoleIDs.V)
			handlers.Default(&f.PositionIDs, u.PositionIDs.V)
			handlers.Default(&f.Status, u.Status)
		} else {
			handlers.Default(&f.Status, 1)
		}
		if strings.TrimSpace(f.Username.Value) == "" || len(f.Username.Value) > 64 || f.Name.Value == "" || f.Status.Value < 1 || f.Status.Value > 2 {
			return web.Errorf(422, "请填写有效的用户名、姓名和状态")
		}
		if f.Gender.Value < 0 || f.Gender.Value > 2 {
			return web.Errorf(422, "请选择有效的性别")
		}
		rolesChanged := !slices.Equal(f.RoleIDs.Value, u.RoleIDs.V)
		departmentChanged := f.DepartmentID.Value != u.DepartmentID
		if u.ID == me.ID && (f.Status.Value != 1 || rolesChanged || departmentChanged) {
			return web.Errorf(403, "不能修改自己的权限、部门或启用状态")
		}
		if f.HomePath.Value == "" {
			f.HomePath.Value = "/dashboard"
		}
		for _, change := range []struct {
			action  string
			changed bool
		}{
			{"roles", rolesChanged},
			{"password", u.ID != 0 && f.Password != ""},
			{"status", u.ID != 0 && f.Status.Value != u.Status},
			{"home", f.HomePath.Value != u.HomePath && (u.ID != 0 || f.HomePath.Value != "/dashboard")},
		} {
			if !change.changed || me.SuperAdmin {
				continue
			}
			action := "admin.users." + change.action
			if !me.Can(action) {
				return web.Errorf(403, "无权执行该操作")
			}
			if u.ID != 0 {
				scope, err := me.Scope(ctx, action)
				if err != nil {
					return err
				}
				if err = scope.CheckRecord(u.ID, u.DepartmentID); err != nil {
					return err
				}
				if !departmentChanged {
					continue
				}
			}
			if err := me.CheckDepartment(ctx, action, f.DepartmentID.Value); err != nil {
				return err
			}
		}
		if u.ID == 0 || f.Password != "" {
			if !models.ValidAdminPassword(f.Password) {
				return web.Errorf(422, "密码至少 6 个字符，最多 72 字节")
			}
			if u.ID == me.ID {
				return web.Errorf(422, "请在个人中心修改密码")
			}
			password, err := hash.Make(ctx, f.Password)
			if err != nil {
				return err
			}
			u.Password = password
		}
		taken, err := model.Query[models.AdminUser]().WhereEq("username", f.Username.Value).WhereNe("id", u.ID).Exists(ctx)
		if err != nil {
			return err
		}
		if taken {
			return web.Errorf(422, "用户名已存在")
		}
		if f.DepartmentID.Value != 0 {
			if err = models.CheckIDs[models.AdminDepartment](ctx, []int64{f.DepartmentID.Value}); err != nil {
				return err
			}
		}
		if err = models.CheckIDs[models.AdminPosition](ctx, f.PositionIDs.Value); err != nil {
			return err
		}
		if u.ID == 0 || departmentChanged {
			if err = me.CheckDepartment(ctx, key, f.DepartmentID.Value); err != nil {
				return err
			}
		}
		if rolesChanged {
			if err = checkRoles(ctx, me, f.RoleIDs.Value); err != nil {
				return err
			}
		}
		if f.HomePath.Value != "/dashboard" && (f.HomePath.Value != u.HomePath || rolesChanged) {
			target := models.AdminUser{SuperAdmin: u.SuperAdmin, RoleIDs: db.NewJSON(f.RoleIDs.Value)}
			if err := target.LoadGrants(ctx); err != nil {
				return err
			}
			items, err := services.Menus(ctx)
			if err != nil {
				return err
			}
			if !hasPage(services.MenuTree(items, &target, false), f.HomePath.Value) {
				return web.Errorf(422, "请选择该管理员有权访问的首页")
			}
		}
		u.HomePath, u.Gender, u.Remark = f.HomePath.Value, f.Gender.Value, handlers.Text(f.Remark)
		if u.ID != 0 && (f.Status.Value == 2 || f.Password != "" || rolesChanged || departmentChanged) {
			if err = services.Revoke(ctx, u.ID, 0); err != nil {
				return err
			}
		}
		if u.ID == 0 && f.AvatarID != 0 {
			newAvatarID = f.AvatarID
		} else if err := services.SetAvatar(ctx, u, handlers.Text(f.Avatar), f.AvatarID); err != nil {
			return err
		}
		u.Username, u.Name, u.Email, u.Phone = f.Username.Value, f.Name.Value, handlers.Text(f.Email), handlers.Text(f.Phone)
		u.Status, u.DepartmentID = f.Status.Value, f.DepartmentID.Value
		u.RoleIDs, u.PositionIDs = db.NewJSON(f.RoleIDs.Value), db.NewJSON(f.PositionIDs.Value)
		return nil
	}, func(u models.AdminUser) int64 { return u.ID }, func(ctx context.Context, u *models.AdminUser) error {
		if newAvatarID == 0 {
			return nil
		}
		if err := services.SetAvatar(ctx, u, "", newAvatarID); err != nil {
			return err
		}
		return model.Save(ctx, u)
	})
}

func hasPage(items []models.AdminMenu, path string) bool {
	for _, m := range items {
		if (m.Type == "page" && m.Path == path) || hasPage(m.Children, path) {
			return true
		}
	}
	return false
}

func mayChange(ctx context.Context, me *models.AdminUser, u models.AdminUser, key string) error {
	if me.SuperAdmin {
		return nil
	}
	if u.SuperAdmin || me.ID == u.ID {
		return web.Errorf(403, "不能管理该账号")
	}
	scope, err := me.Scope(ctx, key)
	if err != nil {
		return err
	}
	if err = scope.CheckRecord(u.ID, u.DepartmentID); err != nil {
		return err
	}
	return checkRoles(ctx, me, u.RoleIDs.V)
}

func checkRoles(ctx context.Context, me *models.AdminUser, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	roles, err := model.Query[models.AdminRole]().FindMany(ctx, ids)
	if err != nil {
		return err
	}
	if len(roles) != len(ids) {
		return web.Errorf(422, "角色已失效或重复")
	}
	for _, role := range roles {
		if !me.MayGrant(role) {
			return web.Errorf(403, "不能管理权限超出自身范围的角色")
		}
	}
	return nil
}

func Destroy(r *web.Request) *web.Response {
	me := models.CurrentUser(r)
	return handlers.Destroy(r, "users", func(ctx context.Context, u models.AdminUser) error {
		if me.ID == u.ID || u.SuperAdmin {
			return web.Errorf(403, "不能删除自己或超级管理员")
		}
		if err := mayChange(ctx, me, u, "admin.users.destroy"); err != nil {
			return err
		}
		if err := services.ClearImage(ctx, "avatar", u.ID); err != nil {
			return err
		}
		return services.Revoke(ctx, u.ID, 0)
	})
}

func DestroyCache(r *web.Request) *web.Response {
	id, err := handlers.ID(r)
	if err != nil {
		return web.Fail(err)
	}
	u, err := model.Find[models.AdminUser](r, id)
	if err != nil {
		return web.Fail(err)
	}
	if u.SuperAdmin {
		return handlers.Error(403, "不能清理超级管理员的缓存")
	}
	if err := mayChange(r, models.CurrentUser(r), u, "admin.users.cache"); err != nil {
		return web.Fail(err)
	}
	if err := services.Audit(r, r, "users", "cache", id, nil, nil); err != nil {
		return web.Fail(err)
	}
	return handlers.Result(nil, event.Dispatch(r, events.InboxChanged{Name: "user.cache-cleared", Users: []int64{id}, ID: id}))
}

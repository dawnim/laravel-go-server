package models

import (
	"context"
	"slices"
	"strconv"

	"go.laravel.com/auth"
	"go.laravel.com/model"
	"go.laravel.com/web"
)

func (u AdminUser) AuthIdentifier() string    { return strconv.FormatInt(u.ID, 10) }
func (u AdminUser) AuthPassword() string      { return u.Password }
func (u AdminUser) AuthRememberToken() string { return "" }

func CurrentUser(ctx context.Context) *AdminUser { return auth.User[AdminUser](ctx) }

func (u *AdminUser) Can(key string) bool {
	return u.SuperAdmin || slices.Contains(u.Permissions, key)
}

// CanAll requires permission and site-wide scope on the same role.
func (u *AdminUser) CanAll(key string) bool {
	return u.SuperAdmin || slices.ContainsFunc(u.Grants, func(role AdminRole) bool {
		return role.Scope == "all" && slices.Contains(role.Permissions.V, key)
	})
}

func Access(key string) auth.Ability[AdminUser] {
	return func(_ context.Context, u *AdminUser) error { return auth.Allow(u.Can(key)) }
}

func (u *AdminUser) LoadGrants(ctx context.Context) error {
	u.Grants, u.Roles, u.Permissions, u.FieldAccess = nil, nil, nil, nil
	u.Level = 0
	if !u.SuperAdmin {
		u.Level = 999
	}
	if len(u.RoleIDs.V) == 0 {
		return nil
	}
	roles, err := model.Query[AdminRole]().WhereIn("id", u.RoleIDs.V).WhereEq("status", 1).Get(ctx)
	if err != nil {
		return err
	}
	u.Grants = roles
	for _, role := range roles {
		u.Level = min(u.Level, role.Level)
		u.Roles = append(u.Roles, role.Name)
		u.Permissions = append(u.Permissions, role.Permissions.V...)
	}
	slices.Sort(u.Permissions)
	u.Permissions = slices.Compact(u.Permissions)
	return nil
}

type DataScope struct {
	all         bool
	ownerID     int64
	departments []int64
}

// Only roles granting this action may contribute to its data scope.
func (u *AdminUser) Scope(ctx context.Context, key string) (DataScope, error) {
	s := DataScope{all: u.SuperAdmin}
	tree := false
	for _, role := range u.Grants {
		if !slices.Contains(role.Permissions.V, key) {
			continue
		}
		switch role.Scope {
		case "all":
			s.all = true
			return s, nil
		case "self":
			s.ownerID = u.ID
		case "tree":
			tree = true
		case "department":
			if u.DepartmentID > 0 {
				s.departments = append(s.departments, u.DepartmentID)
			}
		case "custom":
			s.departments = append(s.departments, role.DepartmentIDs.V...)
		}
	}
	if tree && !s.all && u.DepartmentID > 0 {
		departments, err := model.Query[AdminDepartment]().Get(ctx)
		if err != nil {
			return s, err
		}
		s.departments = append(s.departments, Descendants(departments, u.DepartmentID)...)
	}
	return s, nil
}

// CheckRecord checks an already locked row without querying it a second time.
func (s DataScope) CheckRecord(ownerID, departmentID int64) error {
	if s.all || s.ownerID != 0 && s.ownerID == ownerID || slices.Contains(s.departments, departmentID) {
		return nil
	}
	return web.Errorf(404, "记录不存在")
}

// VisibleRecords applies the current administrator's scope for one action.
func VisibleRecords[T any](ctx context.Context, q *model.Builder[T], key, ownerColumn, departmentColumn string) (*model.Builder[T], error) {
	return visible(ctx, CurrentUser(ctx), q, key, ownerColumn, departmentColumn)
}

func (u *AdminUser) VisibleUsers(ctx context.Context, key string) (*model.Builder[AdminUser], error) {
	return visible(ctx, u, model.Query[AdminUser](), key, "id", "department_id")
}

func visible[T any](ctx context.Context, u *AdminUser, q *model.Builder[T], key, ownerColumn, departmentColumn string) (*model.Builder[T], error) {
	if u == nil {
		return nil, web.Errorf(401, "请先登录")
	}
	s, err := u.Scope(ctx, key)
	if err != nil {
		return nil, err
	}
	if s.all {
		return q, nil
	}
	if s.ownerID == 0 {
		return q.WhereIn(departmentColumn, s.departments), nil
	}
	if len(s.departments) == 0 {
		return q.WhereEq(ownerColumn, s.ownerID), nil
	}
	return q.WhereGroup(func(b *model.Builder[T]) *model.Builder[T] {
		return b.WhereIn(departmentColumn, s.departments).OrWhereEq(ownerColumn, s.ownerID)
	}), nil
}

func (u *AdminUser) AssignableDepartments(ctx context.Context, key string) (*model.Builder[AdminDepartment], bool, error) {
	scope, err := u.Scope(ctx, key)
	if err != nil {
		return nil, false, err
	}
	q := model.Query[AdminDepartment]()
	if !scope.all {
		q = q.WhereIn("id", scope.departments)
	}
	return q, scope.all, nil
}

func (u *AdminUser) CheckDepartment(ctx context.Context, key string, id int64) error {
	s, err := u.Scope(ctx, key)
	if err != nil {
		return err
	}
	if !s.all && !slices.Contains(s.departments, id) {
		return web.Errorf(403, "目标部门超出管理范围")
	}
	return nil
}

func Descendants(all []AdminDepartment, root int64) []int64 {
	children := map[int64][]int64{}
	for _, d := range all {
		children[d.ParentID] = append(children[d.ParentID], d.ID)
	}
	ids := []int64{root}
	for i := 0; i < len(ids); i++ {
		ids = append(ids, children[ids[i]]...)
		delete(children, ids[i])
	}
	return ids
}

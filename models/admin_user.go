package models

import (
	"unicode/utf8"

	"go.laravel.com/db"
)

func ValidAdminPassword(password string) bool {
	return utf8.RuneCountInString(password) >= 6 && len(password) <= 72
}

type AdminUser struct {
	FieldReads   map[string]string   `db:"-" json:"-"`
	FieldAccess  map[string][]string `db:"-" json:"field_access,omitempty"`
	ReadOnly     bool                `db:"-" json:"read_only,omitempty"`
	Level        int                 `db:"-" json:"level"`
	ID           int64               `json:"id"`
	Username     string              `json:"username"`
	Name         string              `json:"name"`
	Password     string              `json:"-"`
	Email        string              `json:"email"`
	Phone        string              `json:"phone"`
	Avatar       string              `json:"avatar"`
	HomePath     string              `json:"home_path"`
	Gender       int                 `json:"gender"`
	Bio          string              `json:"bio"`
	Remark       string              `json:"remark"`
	DepartmentID int64               `json:"department_id"`
	RoleIDs      db.JSON[[]int64]    `db:"role_ids" json:"role_ids"`
	PositionIDs  db.JSON[[]int64]    `db:"position_ids" json:"position_ids"`
	SuperAdmin   bool                `json:"super_admin"`
	Status       int                 `json:"status"`
	LastLoginAt  int64               `json:"last_login_at"`
	Department   string              `db:"-" json:"department"`
	Roles        []string            `db:"-" json:"roles"`
	Permissions  []string            `db:"-" json:"permissions"`
	Grants       []AdminRole         `db:"-" json:"-"`
	SessionID    int64               `db:"-" json:"-"`
	Timestamps
}

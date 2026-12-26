package migrations

import (
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
)

func TestAdminProfileDefaults(t *testing.T) {
	client := laraveltest.New(t, laravel.Options{Drivers: []db.Driver{sqlite.Driver}}, laraveltest.Env(map[string]string{
		"APP_ENV": "testing", "DATABASE_URL": "sqlite::memory:",
	}))
	ctx := client.Context()
	if err := createAdminUsersTable(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.Table("admin_users").Insert(ctx, db.Values{
		"username": "alice", "name": "Alice", "password": "hash", "email": "", "phone": "", "avatar": "/avatar.png",
		"department_id": 1, "role_ids": "[1]", "position_ids": "[]", "super_admin": false, "status": 1,
		"remark": "管理备注", "last_login_at": 0, "created_at": 1, "updated_at": 1,
	}); err != nil {
		t.Fatal(err)
	}
	client.AssertDatabaseHas("admin_users", db.Values{
		"username": "alice", "avatar": "/avatar.png", "remark": "管理备注", "bio": "", "role_ids": "[1]",
	})
}

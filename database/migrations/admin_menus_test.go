package migrations

import (
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
)

func TestMenuDisplayDefaults(t *testing.T) {
	client := laraveltest.New(t, laravel.Options{Drivers: []db.Driver{sqlite.Driver}}, laraveltest.Env(map[string]string{
		"APP_ENV": "testing", "DATABASE_URL": "sqlite::memory:",
	}))
	ctx := client.Context()
	if err := createAdminMenusTable(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.Table("admin_menus").Insert(ctx, db.Values{
		"key": "custom.legacy", "title": "报表", "path": "/legacy", "type": "page", "parent_key": "", "icon": "",
		"sort": 0, "status": 1, "created_at": 1, "updated_at": 1,
	}); err != nil {
		t.Fatal(err)
	}
	client.AssertDatabaseHas("admin_menus", db.Values{
		"key": "custom.legacy", "is_keep_alive": true, "is_hidden": false, "is_fixed_tab": false, "is_full_page": false,
	})
}

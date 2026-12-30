package migrations

import (
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/schema"
)

func TestAdminTables(t *testing.T) {
	c := laraveltest.New(t, laravel.Options{Drivers: []db.Driver{sqlite.Driver}, Migrations: All}, laraveltest.Env(map[string]string{
		"APP_ENV": "testing", "DATABASE_URL": "sqlite::memory:",
	}), laraveltest.RefreshDatabase)
	ctx := c.Context()
	tables, err := schema.Tables(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		name := table.Name
		if !strings.HasPrefix(name, "admin_") {
			continue
		}
		cols, err := schema.Columns(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		if cols[0].Name != "id" || !cols[0].AutoIncrement {
			t.Errorf("%s 应使用自增 id", name)
		}
		for _, col := range cols {
			if strings.HasSuffix(col.Name, "_at") && !strings.Contains(strings.ToLower(col.Type), "int") {
				t.Errorf("%s.%s 应使用整数时间戳", name, col.Name)
			}
		}
		if keys, err := schema.ForeignKeys(ctx, name); err != nil || len(keys) > 0 {
			t.Errorf("%s 外键检查失败 %v %v", name, keys, err)
		}
	}
	c.AssertDatabaseCount("admin_attachment_categories", 6)
	c.AssertDatabaseHas("admin_attachment_categories", db.Values{"owner_type": "admin", "code": "image", "name": "图片"})
	for table, key := range map[string]string{"admin_files": "sha256", "admin_settings": "key"} {
		if ok, err := schema.HasUnique(ctx, table, key); err != nil || !ok {
			t.Errorf("%s.%s 缺少唯一索引 %v", table, key, err)
		}
	}
}

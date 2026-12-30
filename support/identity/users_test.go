package identity

import (
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/schema"
)

type user struct {
	ID       int64
	UniqueID string
}

func TestUserInstallation(t *testing.T) {
	c := laraveltest.New(t, laravel.Options{
		Drivers:  []db.Driver{sqlite.Driver},
		Packages: []laravel.Package{Users[user]{ID: func(u user) int64 { return u.ID }}},
	}, laraveltest.Env(map[string]string{"APP_ENV": "testing", "DATABASE_URL": "sqlite::memory:"}))
	ctx := c.Context()
	if err := schema.Create(ctx, "users", func(t *schema.Blueprint) { t.ID() }); err != nil {
		t.Fatal(err)
	}
	if err := schema.Create(ctx, "admin_settings", func(t *schema.Blueprint) {
		t.String("key").Primary()
		t.JSON("val")
		t.BigInteger("created_at")
		t.BigInteger("updated_at")
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Table("users").Insert(ctx, db.Values{"id": 11}); err != nil {
		t.Fatal(err)
	}
	enc, err := crypt.From(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := install(ctx, enc); err != nil {
		t.Fatal(err)
	}
	codec, err := Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var u user
	if err := model.Create(ctx, &u); err != nil {
		t.Fatal(err)
	}
	if err := install(ctx, enc); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{11, u.ID} {
		value, err := codec.ID2Big(id)
		if err != nil {
			t.Fatal(err)
		}
		c.AssertDatabaseHas("users", db.Values{"id": id, "unique_id": value})
	}
	if _, err := db.Table("admin_settings").WhereEq("key", SettingKey).Delete(ctx); err != nil {
		t.Fatal(err)
	}
	if err := install(ctx, enc); err == nil {
		t.Fatal("不可为已分配的编号重新生成安装密钥")
	}
}

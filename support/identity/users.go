package identity

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/schema"
)

// Users 为宿主的 users 表注册迁移和创建事件。ID 从宿主用户模型读取主键。
type Users[T any] struct {
	ID func(T) int64
}

func (u Users[T]) Register(r *laravel.Registrar) error {
	app := r.Config().App
	r.Migrations(db.Migration{Name: "2026_12_26_000021_initialize_user_identity", Run: func(ctx context.Context) error {
		// 迁移只有数据库上下文，使用注册时取得的 Laravel 加密配置。
		encrypter, err := crypt.New(app.Key, app.Cipher, app.PreviousKeys...)
		if err != nil {
			return err
		}
		return install(ctx, encrypter)
	}})
	r.Listeners(laravel.ListenAtDispatch(func(ctx context.Context, event model.Created[T]) error {
		codec, err := Load(ctx)
		if err != nil {
			return err
		}
		return codec.Assign(ctx, u.ID(event.Model))
	}))
	return nil
}

// UserColumn 在宿主建表时声明用户编号，已有用户表由安装迁移补齐。
func UserColumn(t *schema.Blueprint) {
	t.String("unique_id").Length(32).Default("").Index().Comment("用户编号")
}

func install(ctx context.Context, encrypter *crypt.Encrypter) error {
	has, err := schema.HasColumn(ctx, "users", "unique_id")
	if err != nil {
		return err
	}
	if !has {
		if err := schema.Alter(ctx, "users", UserColumn); err != nil {
			return err
		}
	}
	codec, err := load(ctx, encrypter)
	if db.IsNotFound(err) {
		numbered, checkErr := db.Table("users").WhereNe("unique_id", "").Exists(ctx)
		if checkErr != nil {
			return checkErr
		}
		if numbered {
			return errors.New("用户编号配置缺失，请恢复数据库备份")
		}
		var key [32]byte
		rand.Read(key[:])
		encrypted := encrypter.EncryptString(hex.EncodeToString(key[:]))
		now := time.Now().Unix()
		if _, err = db.Table("admin_settings").InsertOrIgnore(ctx, db.Values{
			"key": SettingKey, "val": db.NewJSON(Codec{Key: encrypted}), "created_at": now, "updated_at": now,
		}); err != nil {
			return err
		}
		codec, err = load(ctx, encrypter)
	}
	if err != nil {
		return err
	}
	for rows, err := range db.Table("users").Select("id").WhereEq("unique_id", "").ChunkByID[struct{ ID int64 }](ctx, 500, "id") {
		if err != nil {
			return err
		}
		for _, row := range rows {
			if err := codec.Assign(ctx, row.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// Load 只读安装密钥。删除或更换密钥会破坏已有编号的映射。
func Load(ctx context.Context) (*Codec, error) {
	encrypter, err := crypt.From(ctx)
	if err != nil {
		return nil, err
	}
	return load(ctx, encrypter)
}

func load(ctx context.Context, encrypter *crypt.Encrypter) (*Codec, error) {
	row, err := db.Table("admin_settings").WhereEq("key", SettingKey).Value[db.JSON[Codec]](ctx, "val")
	if err != nil {
		return nil, err
	}
	key, err := encrypter.DecryptString(row.V.Key)
	if err != nil {
		return nil, err
	}
	return &Codec{Key: key}, nil
}

func (c *Codec) Assign(ctx context.Context, id int64) error {
	number, err := c.ID2Big(id)
	if err != nil {
		return err
	}
	_, err = db.Table("users").WhereEq("id", id).WhereEq("unique_id", "").Update(ctx, db.Values{"unique_id": number})
	return err
}

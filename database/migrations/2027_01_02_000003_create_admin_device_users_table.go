package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAdminDeviceUsersTable(ctx context.Context) error {
	return schema.Create(ctx, "admin_device_users", func(t *schema.Blueprint) {
		t.Comment("系统:设备关联用户")
		t.ID()
		t.BigInteger("device_id").Comment("设备")
		t.BigInteger("user_id").Comment("业务用户").Index()
		t.BigInteger("login_count").Comment("登录次数")
		t.BigInteger("first_login_at").Comment("首次登录时间")
		t.BigInteger("last_login_at").Comment("最近登录时间")
		t.Unique("device_id", "user_id")
	})
}

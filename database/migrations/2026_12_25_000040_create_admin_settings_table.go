package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAdminSettingsTable(ctx context.Context) error {
	return schema.Create(ctx, "admin_settings", func(table *schema.Blueprint) {
		table.Comment("系统:配置分组")
		table.ID()
		table.String("key").Length(96).Unique().Comment("配置组")
		table.JSON("val").Comment("配置内容")
		table.BigInteger("created_at").Comment("创建时间")
		table.BigInteger("updated_at").Comment("更新时间")
	})
}

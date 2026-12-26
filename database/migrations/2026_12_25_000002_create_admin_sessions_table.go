package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAdminSessionsTable(ctx context.Context) error {
	return schema.Create(ctx, "admin_sessions", func(table *schema.Blueprint) {
		table.Comment("系统:管理员会话表")
		table.ID()
		table.BigInteger("user_id").Comment("管理员").Index()
		table.String("token_hash").Length(64).Comment("令牌摘要").Index()
		table.BigInteger("expires_at").Comment("过期时间").Index()
		table.BigInteger("created_at").Comment("创建时间")
	})
}

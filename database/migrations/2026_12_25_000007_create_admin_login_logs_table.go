package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAdminLoginLogsTable(ctx context.Context) error {
	return schema.Create(ctx, "admin_login_logs", func(table *schema.Blueprint) {
		table.Comment("系统:登录日志表")
		table.ID()
		table.BigInteger("user_id").Comment("管理员")
		table.String("username").Comment("登录账号")
		table.String("ip").Comment("请求地址")
		table.Text("user_agent").Comment("客户端")
		table.TinyInteger("status").Comment("状态 1正常 2停用或失败")
		table.String("message").Comment("描述")
		table.BigInteger("created_at").Comment("登录时间").Index()
		table.Index("user_id", "created_at", "id")
	})
}

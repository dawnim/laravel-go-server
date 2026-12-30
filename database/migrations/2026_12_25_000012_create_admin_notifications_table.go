package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAdminNotificationsTable(ctx context.Context) error {
	return schema.Create(ctx, "admin_notifications", func(table *schema.Blueprint) {
		table.Comment("系统:通知表")
		table.ID()
		table.BigInteger("user_id").Comment("接收人")
		table.Index("user_id", "read_at")
		table.String("title").Comment("标题")
		table.Text("body").Comment("正文")
		table.String("path").Comment("页面链接")
		table.BigInteger("read_at").Comment("已读时间")
		table.BigInteger("created_at").Comment("发送时间").Index()
	})
}

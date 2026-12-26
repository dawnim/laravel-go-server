package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAdminMessagesTable(ctx context.Context) error {
	return schema.Create(ctx, "admin_messages", func(table *schema.Blueprint) {
		table.Comment("系统:私信表")
		table.ID()
		table.BigInteger("sender_id").Comment("发送人")
		table.BigInteger("receiver_id").Comment("接收人")
		table.String("request_id").Length(80).Comment("请求标识")
		table.Index("sender_id", "request_id")
		table.Index("sender_id", "receiver_id", "id")
		table.Index("receiver_id", "read_at")
		table.Text("body").Comment("消息内容")
		table.BigInteger("attachment_id").Comment("附件").Index()
		table.BigInteger("read_at").Comment("已读时间")
		table.BigInteger("created_at").Comment("发送时间").Index()
	})
}

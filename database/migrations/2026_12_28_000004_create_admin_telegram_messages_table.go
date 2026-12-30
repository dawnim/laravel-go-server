package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAdminTelegramMessagesTable(ctx context.Context) error {
	return schema.Create(ctx, "admin_telegram_messages", func(t *schema.Blueprint) {
		t.Comment("系统:Telegram 消息")
		t.ID()
		t.String("bot_id").Length(32).Comment("机器人编号")
		t.String("chat_id").Length(64).Comment("会话编号或频道名")
		t.BigInteger("message_id").Comment("Telegram 消息编号")
		t.Text("payload").Comment("待发送内容")
		t.String("status").Length(16).Comment("投递状态")
		t.BigInteger("version").Comment("内容版本")
		t.BigInteger("created_at").Comment("创建时间")
		t.BigInteger("updated_at").Comment("更新时间")
	})
}

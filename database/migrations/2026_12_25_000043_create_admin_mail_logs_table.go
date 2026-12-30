package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAdminMailLogsTable(ctx context.Context) error {
	return schema.Create(ctx, "admin_mail_logs", func(t *schema.Blueprint) {
		t.Comment("系统:邮件发送日志表")
		t.ID()
		t.BigInteger("user_id").Comment("操作管理员")
		t.String("email").Comment("收件人")
		t.String("subject").Comment("主题")
		t.String("mailer").Comment("邮件通道")
		t.TinyInteger("status").Comment("结果 1成功 2失败")
		t.String("message").Comment("结果说明")
		t.String("sender").Default("").Comment("发件邮箱")
		t.String("gateway").Default("").Comment("邮件主机")
		t.BigInteger("created_at").Comment("发送时间").Index()
		t.Index("user_id", "created_at", "id")
	})
}

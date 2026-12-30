package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAdminAlertActionsTable(ctx context.Context) error {
	return schema.Create(ctx, "admin_alert_actions", func(table *schema.Blueprint) {
		table.Comment("系统:告警处置记录")
		table.ID()
		table.BigInteger("alert_id").Comment("告警").Index()
		table.BigInteger("user_id").Comment("管理员")
		table.String("username").Comment("操作账号")
		table.TinyInteger("status").Comment("状态 1重新打开 2已处理 3已忽略")
		table.String("remark").Length(512).Comment("处置说明")
		table.BigInteger("created_at").Comment("处置时间")
	})
}

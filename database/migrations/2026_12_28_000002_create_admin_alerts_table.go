package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAdminAlertsTable(ctx context.Context) error {
	return schema.Create(ctx, "admin_alerts", func(table *schema.Blueprint) {
		table.Comment("系统:安全告警")
		table.ID()
		table.String("rule").Length(48).Comment("规则")
		table.String("subject").Length(128).Comment("聚合对象")
		table.String("level").Length(12).Comment("告警等级")
		table.String("summary").Comment("触发原因")
		table.JSON("evidence").Comment("关联记录编号")
		table.Integer("hits").Comment("命中次数")
		table.BigInteger("started_at").Comment("窗口开始时间")
		table.BigInteger("created_at").Comment("告警时间").Index()
		table.TinyInteger("status").Default(1).Comment("状态 1待处理 2已处理 3已忽略")
		table.Unique("rule", "subject", "started_at")
		table.Index("status", "created_at")
	})
}

package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAdminBackupPlansTable(ctx context.Context) error {
	return schema.Create(ctx, "admin_backup_plans", func(t *schema.Blueprint) {
		t.Comment("系统:数据库备份计划")
		t.ID()
		t.String("name").Comment("名称")
		t.String("connection").Comment("数据库连接")
		t.String("disk").Comment("私有磁盘")
		t.String("time").Length(5).Comment("本地执行时间")
		t.String("timezone").Comment("时区")
		t.Integer("daily").Comment("日备保留份数")
		t.Integer("weekly").Comment("周备保留份数")
		t.Boolean("enabled").Comment("是否启用")
		t.BigInteger("next_at").Comment("下次执行时间")
		t.BigInteger("created_at").Comment("创建时间")
		t.BigInteger("updated_at").Comment("更新时间")
		t.Index("enabled", "next_at")
	})
}

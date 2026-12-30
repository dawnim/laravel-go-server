package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAdminTasksTable(ctx context.Context) error {
	return schema.Create(ctx, "admin_tasks", func(t *schema.Blueprint) {
		t.Comment("系统:在线定时任务")
		t.ID()
		t.String("name").Comment("名称")
		t.String("cron").Comment("五段式 Cron")
		t.String("timezone").Comment("时区")
		t.BigInteger("next_at").Comment("下次执行时间")
		t.Boolean("enabled").Comment("是否启用")
		t.String("method").Length(12).Comment("GET、POST 或 MONITOR")
		t.Text("url").Comment("目标地址")
		t.Text("params").Comment("JSON 参数")
		t.Integer("timeout").Comment("超时秒数")
		t.Integer("retries").Comment("额外尝试次数")
		t.String("overlap").Length(12).Default("skip").Comment("重叠处理：skip 跳过、queue 排队、parallel 并行")
		t.BigInteger("created_at").Comment("创建时间")
		t.BigInteger("updated_at").Comment("更新时间")
		t.Index("enabled", "next_at")
	})
}

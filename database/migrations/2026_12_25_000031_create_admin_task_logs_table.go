package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAdminTaskLogsTable(ctx context.Context) error {
	return schema.Create(ctx, "admin_task_logs", func(t *schema.Blueprint) {
		t.Comment("系统:定时任务执行日志")
		t.ID()
		t.BigInteger("task_id").Comment("在线任务编号")
		t.String("name").Comment("任务名称")
		t.String("status").Length(16).Comment("执行结果")
		t.Integer("code").Comment("HTTP 响应状态")
		t.BigInteger("duration_ms").Comment("执行耗时毫秒")
		t.Text("error").Comment("异常摘要")
		t.BigInteger("created_at").Comment("执行时间").Index()
		t.BigInteger("started_at").Default(0).Comment("开始请求时间")
		t.Index("task_id", "created_at")
		t.Index("status", "task_id", "id")
	})
}

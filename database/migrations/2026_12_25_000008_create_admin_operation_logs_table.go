package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAdminOperationLogsTable(ctx context.Context) error {
	return schema.Create(ctx, "admin_operation_logs", func(table *schema.Blueprint) {
		table.Comment("系统:操作日志表")
		table.ID()
		table.BigInteger("user_id").Comment("管理员")
		table.String("username").Comment("登录账号")
		table.String("ip").Comment("请求地址")
		table.Text("user_agent").Comment("客户端")
		table.String("action").Comment("动作")
		table.String("resource").Comment("资源")
		table.BigInteger("resource_id").Comment("资源标识")
		table.LongText("before").Comment("变更前")
		table.LongText("after").Comment("变更后")
		table.String("message").Comment("描述")
		table.TinyInteger("status").Comment("状态 1正常 2停用或失败")
		table.String("route").Default("").Comment("操作路由")
		table.BigInteger("created_at").Comment("操作时间").Index()
		table.Index("user_id", "created_at", "id")
	})
}

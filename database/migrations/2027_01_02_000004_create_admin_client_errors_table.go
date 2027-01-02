package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAdminClientErrorsTable(ctx context.Context) error {
	return schema.Create(ctx, "admin_client_errors", func(t *schema.Blueprint) {
		t.Comment("系统:客户端异常")
		t.ID()
		t.BigInteger("device_id").Comment("设备")
		t.String("active_date").Length(10).Comment("发生日期")
		t.String("app_version").Length(32).Comment("应用版本")
		t.String("resource_version").Length(32).Comment("资源版本")
		t.String("error_code").Length(64).Comment("异常类型")
		t.BigInteger("occurrences").Comment("发生次数")
		t.BigInteger("last_at").Comment("最后发生时间").Index()
		t.Unique("device_id", "active_date", "app_version", "resource_version", "error_code").Name("admin_client_errors_daily")
	})
}

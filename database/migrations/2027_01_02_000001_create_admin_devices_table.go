package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAdminDevicesTable(ctx context.Context) error {
	return schema.Create(ctx, "admin_devices", func(t *schema.Blueprint) {
		t.Comment("系统:设备")
		t.ID()
		t.String("device_key").Length(36).Comment("客户端 UUID")
		t.String("platform").Length(12).Comment("平台")
		t.String("manufacturer").Length(64).Comment("制造商")
		t.String("model").Length(128).Comment("型号")
		t.String("os_version").Length(64).Comment("系统版本")
		t.String("app_version").Length(32).Comment("应用版本")
		t.String("resource_version").Length(32).Comment("资源版本")
		t.String("first_version").Length(32).Comment("激活版本")
		t.String("channel").Length(32).Comment("分发渠道")
		t.String("language").Length(32).Comment("语言")
		t.String("timezone").Length(64).Comment("时区")
		t.String("first_region").Comment("激活地区")
		t.String("last_region").Comment("最近地区")
		t.BigInteger("activated_at").Comment("首次激活时间").Index()
		t.BigInteger("last_active_at").Comment("最近活跃时间").Index()
		t.Unique("platform", "device_key")
	})
}

package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAdminDeviceDaysTable(ctx context.Context) error {
	return schema.Create(ctx, "admin_device_days", func(t *schema.Blueprint) {
		t.Comment("系统:设备活跃日")
		t.ID()
		t.BigInteger("device_id").Comment("设备").Index()
		t.String("active_date").Length(10).Comment("活跃日期")
		t.Unique("active_date", "device_id")
	})
}

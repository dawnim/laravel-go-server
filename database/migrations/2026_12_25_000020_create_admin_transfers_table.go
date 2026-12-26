package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAdminTransfersTable(ctx context.Context) error {
	return schema.Create(ctx, "admin_transfers", func(t *schema.Blueprint) {
		t.Comment("系统:数据导入与异步产物")
		t.ID()
		t.BigInteger("user_id").Comment("申请人")
		t.String("kind").Length(24).Comment("任务类型")
		t.String("resource").Length(64).Comment("业务资源")
		t.String("name").Comment("文件名")
		t.String("format").Length(12).Comment("文件格式")
		t.Text("filters").Comment("筛选条件")
		t.String("disk").Comment("私有存储磁盘")
		t.String("path").Comment("私有存储路径")
		t.String("status").Length(24).Comment("任务状态")
		t.Integer("progress").Comment("进度百分比")
		t.BigInteger("count").Comment("数据行数")
		t.Text("error").Comment("失败摘要")
		t.BigInteger("expires_at").Comment("文件过期时间").Index()
		t.BigInteger("created_at").Comment("申请时间")
		t.BigInteger("updated_at").Comment("状态更新时间")
		t.Index("user_id", "kind", "status")
	})
}

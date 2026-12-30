package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAdminFilesTable(ctx context.Context) error {
	return schema.Create(ctx, "admin_files", func(table *schema.Blueprint) {
		table.Comment("系统:存储文件表")
		table.ID()
		table.String("sha256").Length(64).Comment("SHA-256 内容摘要").Unique()
		table.String("path").Comment("存储路径")
		table.String("disk").Comment("存储磁盘")
		table.BigInteger("size").Comment("字节数")
		table.String("mime").Comment("文件类型")
		table.BigInteger("unreferenced_at").Comment("最后一个引用移除时间").Index()
		table.BigInteger("retained_at").Default(0).Comment("人工保留时间").Index()
		table.Integer("width").Default(0).Comment("原图宽度")
		table.Integer("height").Default(0).Comment("原图高度")
		table.String("thumbnail").Default("").Comment("预览图路径")
		table.BigInteger("created_at").Comment("上传时间")
	})
}

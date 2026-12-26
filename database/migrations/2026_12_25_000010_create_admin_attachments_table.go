package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAdminAttachmentsTable(ctx context.Context) error {
	return schema.Create(ctx, "admin_attachments", func(table *schema.Blueprint) {
		table.Comment("系统:附件表")
		table.ID()
		table.ForeignID("file_id").Comment("文件编号").Index()
		table.String("name").Comment("附件名")
		table.BigInteger("user_id").Comment("上传者")
		table.String("owner_type").Length(32).Comment("所属身份")
		table.String("scope").Length(32).Comment("业务归属")
		table.Index("owner_type", "user_id", "scope")
		table.Index("scope", "created_at", "id")
		table.BigInteger("category_id").Comment("分类")
		table.Index("scope", "owner_type", "category_id").Name("admin_attachments_categories")
		table.BigInteger("created_at").Comment("创建时间")
		table.BigInteger("updated_at").Comment("修改时间")
	})
}

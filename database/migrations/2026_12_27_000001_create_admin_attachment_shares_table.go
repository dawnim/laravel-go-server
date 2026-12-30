package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAdminAttachmentSharesTable(ctx context.Context) error {
	return schema.Create(ctx, "admin_attachment_shares", func(table *schema.Blueprint) {
		table.Comment("系统:附件公开地址")
		table.ID()
		table.ForeignID("attachment_id").Comment("附件编号").Unique()
		table.String("name").Length(64).Comment("公开文件名").Unique()
		table.BigInteger("created_at").Comment("公开时间")
	})
}

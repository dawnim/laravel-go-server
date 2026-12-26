package migrations

import (
	"context"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/schema"
)

func createAdminAttachmentCategoriesTable(ctx context.Context) error {
	if err := schema.Create(ctx, "admin_attachment_categories", func(table *schema.Blueprint) {
		table.Comment("系统:附件分类表")
		table.ID()
		table.String("owner_type").Length(32).Comment("所属身份")
		table.BigInteger("user_id").Comment("上传者")
		table.String("code").Length(16).Default("").Comment("自动归类标识")
		table.String("name").Length(80).Comment("分类名")
		table.BigInteger("parent_id").Default(0).Comment("上级分类").Index()
		table.Integer("sort").Default(100).Comment("排序")
		table.BigInteger("created_at").Comment("创建时间")
		table.BigInteger("updated_at").Comment("修改时间")
		table.Index("owner_type", "user_id")
	}); err != nil {
		return err
	}
	now := time.Now().Unix()
	var rows []db.Values
	for _, category := range []struct{ code, name string }{
		{"image", "图片"}, {"video", "视频"}, {"audio", "音频"}, {"document", "文档"}, {"archive", "压缩包"}, {"other", "其他"},
	} {
		rows = append(rows, db.Values{
			"owner_type": "admin", "user_id": 0, "code": category.code, "name": category.name, "created_at": now, "updated_at": now,
		})
	}
	return db.Table("admin_attachment_categories").Insert(ctx, rows...)
}

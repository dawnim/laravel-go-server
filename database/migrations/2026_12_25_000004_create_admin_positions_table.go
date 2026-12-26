package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAdminPositionsTable(ctx context.Context) error {
	return schema.Create(ctx, "admin_positions", func(table *schema.Blueprint) {
		table.Comment("系统:岗位表")
		table.ID()
		table.String("name").Comment("岗位名称")
		table.String("code").Comment("标识").Index()
		table.Integer("sort").Comment("排序")
		table.TinyInteger("status").Comment("状态 1正常 2停用或失败")
		table.String("remark").Comment("备注")
		table.BigInteger("created_at").Comment("创建时间")
		table.BigInteger("updated_at").Comment("修改时间")
	})
}

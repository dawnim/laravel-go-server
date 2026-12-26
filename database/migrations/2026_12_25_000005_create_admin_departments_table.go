package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAdminDepartmentsTable(ctx context.Context) error {
	return schema.Create(ctx, "admin_departments", func(table *schema.Blueprint) {
		table.Comment("系统:部门表")
		table.ID()
		table.String("name").Comment("部门名称")
		table.String("code").Comment("标识").Index()
		table.BigInteger("parent_id").Comment("上级部门").Index()
		table.String("leader").Comment("负责人")
		table.Integer("sort").Comment("排序")
		table.TinyInteger("status").Comment("状态 1正常 2停用或失败")
		table.String("remark").Comment("备注")
		table.BigInteger("created_at").Comment("创建时间")
		table.BigInteger("updated_at").Comment("修改时间")
	})
}

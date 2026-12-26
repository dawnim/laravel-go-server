package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAdminRolesTable(ctx context.Context) error {
	return schema.Create(ctx, "admin_roles", func(table *schema.Blueprint) {
		table.Comment("系统:角色表")
		table.ID()
		table.String("name").Comment("角色名称")
		table.String("code").Comment("标识").Index()
		table.String("scope").Comment("数据范围")
		table.Text("department_ids").Comment("自定义部门")
		table.Text("permissions").Comment("权限标识")
		table.Integer("sort").Comment("排序")
		table.TinyInteger("status").Comment("状态 1正常 2停用或失败")
		table.String("remark").Comment("备注")
		table.Integer("level").Default(100).Comment("角色级别，数值越小级别越高")
		table.BigInteger("created_at").Comment("创建时间")
		table.BigInteger("updated_at").Comment("修改时间")
	})
}

package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAdminUsersTable(ctx context.Context) error {
	return schema.Create(ctx, "admin_users", func(table *schema.Blueprint) {
		table.Comment("系统:管理员表")
		table.ID()
		table.String("username").Comment("用户名").Index()
		table.String("name").Comment("姓名")
		table.String("password").Comment("密码哈希")
		table.String("email").Comment("邮箱")
		table.String("phone").Comment("手机号")
		table.String("avatar").Comment("头像")
		table.BigInteger("department_id").Comment("所属部门").Index()
		table.Text("role_ids").Comment("角色")
		table.Text("position_ids").Comment("岗位")
		table.Boolean("super_admin").Comment("超级管理员")
		table.TinyInteger("status").Comment("状态 1正常 2停用或失败").Index()
		table.BigInteger("last_login_at").Comment("最近登录时间")
		table.String("home_path").Default("/dashboard").Comment("登录首页")
		table.Integer("gender").Default(0).Comment("性别 0保密 1男 2女")
		table.String("remark").Default("").Comment("备注")
		table.String("bio").Length(500).Default("").Comment("个人介绍")
		table.BigInteger("created_at").Comment("创建时间")
		table.BigInteger("updated_at").Comment("修改时间")
	})
}

package migrations

import (
	"context"

	"go.laravel.com/schema"
)

func createAdminMenusTable(ctx context.Context) error {
	return schema.Create(ctx, "admin_menus", func(table *schema.Blueprint) {
		table.Comment("系统:自定义菜单表")
		table.ID()
		table.String("key").Comment("菜单标识").Index()
		table.String("parent_key").Comment("上级菜单标识")
		table.String("title").Comment("标题")
		table.String("path").Comment("路径")
		table.String("icon").Comment("图标")
		table.String("type").Comment("类型")
		table.Integer("sort").Comment("排序")
		table.TinyInteger("status").Comment("状态 1正常 2停用或失败")
		table.Boolean("is_hidden").Default(false).Comment("隐藏菜单")
		table.Boolean("is_fixed_tab").Default(false).Comment("固定标签页")
		table.Boolean("is_keep_alive").Default(true).Comment("缓存页面")
		table.Boolean("is_full_page").Default(false).Comment("全屏显示")
		table.Boolean("is_iframe").Default(false).Comment("内嵌外链")
		table.BigInteger("created_at").Comment("创建时间")
		table.BigInteger("updated_at").Comment("修改时间")
	})
}

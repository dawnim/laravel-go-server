package commands

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/console"

	"github.com/dawnim/laravel-go-server/services"
)

type Generate struct {
	preview, asJSON                    bool
	title, definition, mode, directory string
}

func (*Generate) Name() string { return "admin:generate" }
func (*Generate) Description() string {
	return "从业务表或字段定义生成管理页面、模型、接口和权限"
}
func (*Generate) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "TABLE", Required: true, Description: "业务数据表"}}
}
func (g *Generate) Flags(f *flag.FlagSet) {
	f.BoolVar(&g.preview, "preview", false, "只预览生成结果")
	f.BoolVar(&g.asJSON, "json", false, "输出 JSON")
	f.StringVar(&g.mode, "mode", "", "页面模式 simple 或 full")
	f.StringVar(&g.title, "title", "", "菜单标题")
	f.StringVar(&g.directory, "directory", "", "页面子目录，如 shop，默认 admin/src/views 根目录")
	f.StringVar(&g.definition, "definition", "", "使用字段定义 JSON 文件")
}

func (g *Generate) Run(ctx context.Context, c *console.Console) error {
	if config.From(ctx).App.Env != config.Local {
		return errors.New("请在本地开发环境生成代码")
	}
	var d services.Definition
	if g.definition != "" {
		data, err := os.ReadFile(g.definition)
		if err != nil {
			return err
		}
		if err = json.Unmarshal(data, &d); err != nil {
			return err
		}
		if d.Table != c.Args[0] {
			return errors.New("字段定义与目标表不一致")
		}
	} else {
		var err error
		d, err = services.Describe(ctx, c.Args[0])
		if err != nil {
			return err
		}
	}
	if g.mode != "" {
		d.Mode = g.mode
	}
	if g.directory != "" {
		d.Directory = g.directory
	}
	if g.title != "" {
		d.Title = g.title
	}
	files, err := services.Generate(ctx, d)
	if err != nil {
		return err
	}
	if g.asJSON {
		if err := json.NewEncoder(c.Stdout()).Encode(files); err != nil {
			return err
		}
	} else {
		for _, f := range files {
			c.Linef("%-10s %s", f.State, f.Path)
		}
	}
	if g.preview {
		return nil
	}
	return services.WriteSources(files)
}

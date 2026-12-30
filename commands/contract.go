package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/console"

	"github.com/dawnim/laravel-go-server/routes"
	"github.com/dawnim/laravel-go-server/services"
)

type Contract struct {
	catalog                                                          *routes.Catalog
	name, description, output, from, route, permission, model, table string
	json                                                             bool
}

func RegisterContract(r *laravel.Registrar, d *routes.Catalog) {
	for name, description := range map[string]string{
		"inspect":  "按路由、权限、模型或表名查找接口",
		"openapi":  "生成 OpenAPI 3.1 接口文档",
		"types":    "生成后台接口 TypeScript 类型",
		"snapshot": "保存路由、权限与字段快照",
		"check":    "检查接口权限及与基准快照的差异",
	} {
		r.Commands(&Contract{name: name, description: description, catalog: d})
	}
}

func (c *Contract) Name() string        { return "admin:" + c.name }
func (c *Contract) Description() string { return c.description }
func (c *Contract) Flags(f *flag.FlagSet) {
	switch c.name {
	case "inspect":
		f.StringVar(&c.route, "route", "", "路由名、方法或路径")
		f.StringVar(&c.permission, "permission", "", "权限标识")
		f.StringVar(&c.model, "model", "", "模型名称")
		f.StringVar(&c.table, "table", "", "数据表")
		f.BoolVar(&c.json, "json", false, "以 JSON 输出")
	case "check":
		f.StringVar(&c.from, "from", "", "对比上次生成的快照")
	default:
		f.StringVar(&c.output, "output", "", "输出文件，默认写到终端")
	}
}

type snapshot struct {
	Routes      []routes.Endpoint `json:"routes"`
	Permissions []string          `json:"permissions"`
}

func (c *Contract) Run(ctx context.Context, out *console.Console) error {
	endpoints := c.catalog.Endpoints()
	var result any
	switch c.name {
	case "inspect":
		endpoints = slices.DeleteFunc(endpoints, func(e routes.Endpoint) bool {
			return !strings.Contains(e.Method+" "+e.Path+" "+e.Name+" "+strings.Join(e.Permissions, " "), c.route) || c.permission != "" && !slices.Contains(e.Permissions, c.permission) || !strings.Contains(e.Model, c.model) || c.table != "" && e.Table != c.table
		})
		if !c.json {
			for _, e := range endpoints {
				out.Linef("%s %s  %s  %s  %s  %s %s", e.Method, e.Path, e.Handler, e.Source, strings.Join(e.Permissions, ","), e.Model, e.Table)
			}
			return nil
		}
		result = endpoints
	case "snapshot", "check":
		s := snapshot{Routes: endpoints}
		menus := append(services.SystemMenus(), laravel.ServicesOf[*services.Navigation](ctx).Business...)
		s.Permissions = services.PermissionKeys(menus)
		slices.Sort(s.Permissions)
		if c.name == "check" {
			var old snapshot
			if c.from != "" {
				data, err := os.ReadFile(c.from)
				if err != nil {
					return err
				}
				if err = json.Unmarshal(data, &old); err != nil {
					return err
				}
				if len(old.Routes) == 0 {
					return errors.New("快照中没有路由")
				}
			}
			if err := s.check(old); err != nil {
				return err
			}
			out.Success(fmt.Sprintf("%d 个接口，%d 项权限", len(s.Routes), len(s.Permissions)))
			return nil
		}
		result = s
	case "openapi":
		result = routes.OpenAPI(endpoints)
	case "types":
		result = typescript(endpoints)
	}
	var data []byte
	if text, ok := result.(string); ok {
		data = []byte(text)
	} else {
		var err error
		data, err = json.MarshalIndent(result, "", "  ")
		if err != nil {
			return err
		}
		data = append(data, '\n')
	}
	if c.output != "" {
		return os.WriteFile(c.output, data, 0644)
	}
	_, err := out.Stdout().Write(data)
	return err
}

func (s snapshot) check(old snapshot) error {
	var issues []string
	current := map[string]routes.Endpoint{}
	for _, e := range s.Routes {
		key := e.Method + " " + e.Path
		current[key] = e
		for _, p := range e.Permissions {
			if !slices.Contains(s.Permissions, p) {
				issues = append(issues, key+" 未定义权限 "+p)
			}
		}
	}
	for _, p := range old.Permissions {
		if !slices.Contains(s.Permissions, p) {
			issues = append(issues, "已删除权限 "+p)
		}
	}
	for _, e := range old.Routes {
		key := e.Method + " " + e.Path
		next, ok := current[key]
		if !ok {
			issues = append(issues, "已删除接口 "+key)
			continue
		}
		if !slices.Equal(e.Permissions, next.Permissions) || !reflect.DeepEqual(e.Middleware, next.Middleware) {
			issues = append(issues, key+" 权限或中间件变更")
		}
		for _, pair := range [][2]map[string]string{{e.Input, next.Input}, {e.Output, next.Output}} {
			for field, kind := range pair[0] {
				if pair[1][field] != kind {
					issues = append(issues, key+" 字段删除或类型变更 "+field)
				}
			}
		}
	}
	if len(issues) > 0 {
		slices.Sort(issues)
		return errors.New(strings.Join(issues, "\n"))
	}
	return nil
}

func typescript(endpoints []routes.Endpoint) string {
	var b bytes.Buffer
	b.WriteString("export interface AdminAPI {\n")
	for _, e := range endpoints {
		if e.Model == "" {
			continue
		}
		fmt.Fprintf(&b, "  %q: { input: ", e.Method+" "+e.Path)
		for i, fields := range []map[string]string{e.Input, e.Output} {
			if i == 1 {
				b.WriteString(", data: ")
				if e.List {
					b.WriteString("{ page: number, per_page: number, total: number, items: Array<")
				}
			}
			if fields == nil {
				b.WriteString("void")
				continue
			}
			b.WriteString("{ ")
			for _, key := range slices.Sorted(maps.Keys(fields)) {
				fmt.Fprintf(&b, "%q?: %s, ", key, fields[key])
			}
			b.WriteString("}")
			if i == 1 && e.List {
				b.WriteString("> }")
			}
		}
		b.WriteString(" }\n")
	}
	b.WriteString("}\n")
	return b.String()
}

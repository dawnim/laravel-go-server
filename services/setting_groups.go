package services

import (
	"cmp"
	"context"
	"crypto/rand"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/microcosm-cc/bluemonday"
	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/web"
)

// 仅保存在线定义。配置值和代码注册的配置共用分组存储及密钥脱敏。
const definitionsKey = "_groups"

type SettingGroup struct {
	Revision string         `json:"revision"`
	Code     string         `json:"code"`
	Name     string         `json:"name"`
	Remark   string         `json:"remark"`
	Fields   []SettingField `json:"fields"`
}

type SettingField struct {
	Key      string   `json:"key"`
	Previous string   `json:"previous,omitempty"`
	Label    string   `json:"label"`
	Type     string   `json:"type"`
	Sort     int      `json:"sort"`
	Remark   string   `json:"remark"`
	Choices  []Choice `json:"choices,omitempty"`
}

type Choice struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

var settingCode = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,46}$`)
var settingHTML = bluemonday.UGCPolicy()

func settingGroups(ctx context.Context) ([]SettingGroup, error) {
	row, err := db.Table("admin_settings").WhereEq("key", definitionsKey).Value[db.JSON[[]SettingGroup]](ctx, "val")
	if db.IsNotFound(err) {
		return nil, nil
	}
	return row.V, err
}

func (c *optionCatalog) reserved(code string) bool {
	if code == "site" || code == "custom" || code == "local" || code == "default" {
		return true
	}
	for key := range c.fields {
		if prefix, _ := optionPath(key); prefix == code {
			return true
		}
	}
	return false
}

func optionDefinitions(ctx context.Context) (*optionCatalog, error) {
	base := laravel.ServicesOf[*optionCatalog](ctx)
	groups, err := settingGroups(ctx)
	if err != nil || len(groups) == 0 {
		return base, err
	}
	c := &optionCatalog{groups: slices.Clone(base.groups), fields: maps.Clone(base.fields), telegram: base.telegram, custom: map[string]SettingGroup{}}
	for _, g := range groups {
		if base.reserved(g.Code) {
			return nil, web.Errorf(409, "配置标识与代码定义冲突，请检查 %s", g.Code)
		}
		group := OptionGroup{Name: g.Name, Kind: g.Code, Options: []Option{}}
		for _, field := range g.Fields {
			f := Option{Key: g.Code + "." + field.Key, Label: field.Label, Type: field.Type, Default: ""}
			if field.Type == "boolean" {
				f.Default = false
			}
			group.Options = append(group.Options, f)
			c.fields[f.Key] = f
		}
		c.custom[g.Code] = g
		c.groups = append(c.groups, group)
	}
	return c, nil
}

func (f SettingField) allowed(text string) bool {
	if f.Type != "select" && f.Type != "radio" || text == "" {
		return true
	}
	return slices.ContainsFunc(f.Choices, func(choice Choice) bool { return choice.Value == text })
}

func (g *SettingGroup) validate() error {
	if !settingCode.MatchString(g.Code) || strings.TrimSpace(g.Name) == "" {
		return web.Errorf(422, "请填写配置名称和有效的配置标识")
	}
	seen := map[string]bool{}
	for i := range g.Fields {
		f := &g.Fields[i]
		if seen[f.Key] || !settingCode.MatchString(f.Key) || strings.TrimSpace(f.Label) == "" {
			return web.Errorf(422, "请检查配置标题和标识，标识不能重复")
		}
		seen[f.Key] = true
		switch f.Type {
		case "select", "radio":
			values := map[string]bool{}
			for _, v := range f.Choices {
				if strings.TrimSpace(v.Label) == "" || strings.TrimSpace(v.Value) == "" || values[v.Value] {
					return web.Errorf(422, "请填写选项名称和不重复的选项值")
				}
				values[v.Value] = true
			}
			if len(values) == 0 {
				return web.Errorf(422, "请添加选项")
			}
		case "text", "textarea", "image", "file", "editor", "boolean", "secret":
			f.Choices = nil
		default:
			return web.Errorf(422, "组件类型无效")
		}
	}
	slices.SortStableFunc(g.Fields, func(a, b SettingField) int { return cmp.Compare(b.Sort, a.Sort) })
	return nil
}

func (g SettingGroup) checkRevision(revision string) error {
	if g.Revision != revision {
		return web.Errorf(409, "配置分组已变更，请刷新后重试")
	}
	return nil
}

func (g *SettingGroup) prepare(ctx context.Context, groups []SettingGroup, code string) error {
	if err := g.validate(); err != nil {
		return err
	}
	if g.Code != code {
		exists, err := db.Table("admin_settings").WhereEq("key", g.Code).Exists(ctx)
		if err != nil {
			return err
		}
		base := laravel.ServicesOf[*optionCatalog](ctx)
		if base.reserved(g.Code) || exists || slices.ContainsFunc(groups, func(prev SettingGroup) bool { return prev.Code == g.Code }) {
			return web.Errorf(422, "配置标识已存在")
		}
	}
	if code == "" {
		for i := range g.Fields {
			g.Fields[i].Previous = ""
		}
	}
	g.Revision = rand.Text()
	return nil
}

func (f SettingField) canKeep(prev SettingField, value any) bool {
	if f.Type == "secret" {
		return true
	}
	text, _ := value.(string)
	if f.Type == "editor" && prev.Type != "editor" && settingHTML.Sanitize(text) != text {
		return false
	}
	return (Option{Type: f.Type}).accepts(value) && f.allowed(text)
}

// 字段改名时迁移原值。密钥不允许变成可见字段。
func (g *SettingGroup) moveValues(ctx context.Context, old SettingGroup) error {
	data, err := readOptions(ctx, old.Code)
	if err != nil {
		return err
	}
	previous := make(map[string]SettingField, len(old.Fields))
	for _, f := range old.Fields {
		previous[f.Key] = f
	}
	used := map[string]bool{}
	images := map[string]string{}
	values := map[string]any{}
	for i, f := range g.Fields {
		key := cmp.Or(f.Previous, f.Key)
		prev, exists := previous[key]
		if used[key] || f.Previous != "" && !exists {
			return web.Errorf(422, "请选择有效且不重复的原配置项")
		}
		used[key] = true
		g.Fields[i].Previous = ""
		if !exists {
			continue
		}
		if (prev.Type == "secret") != (f.Type == "secret") {
			return web.Errorf(422, "密钥与其他类型不能互相转换")
		}
		value := data[old.Code][key]
		if value == nil || value == "" {
			continue
		}
		if !f.canKeep(prev, value) {
			return web.Errorf(422, "配置项「%s」的现有值与新配置不兼容，请先修改原值", f.Label)
		}
		values[f.Key] = value
		if f.Type == "image" || f.Type == "editor" {
			images[f.Key] = f.Type
		}
	}
	if g.Code != old.Code {
		if _, err := db.Table("admin_settings").WhereEq("key", old.Code).Update(ctx, db.Values{"key": g.Code}); err != nil {
			return err
		}
	}
	if err := syncSettingImages(ctx, g.Code, values, images); err != nil {
		return err
	}
	return SaveGroup(ctx, g.Code, db.NewJSON(values))
}

func ChangeSettingGroup(r *web.Request, code, revision string, next *SettingGroup) error {
	return ChangeDirectory(r, func(ctx context.Context) error {
		groups, err := settingGroups(ctx)
		if err != nil {
			return err
		}
		index := slices.IndexFunc(groups, func(g SettingGroup) bool { return g.Code == code })
		var old SettingGroup
		if code != "" {
			if index < 0 || laravel.ServicesOf[*optionCatalog](ctx).reserved(code) {
				return web.Errorf(422, "请选择在线创建的配置分组")
			}
			old = groups[index]
			if err := old.checkRevision(revision); err != nil {
				return err
			}
		}
		if next != nil {
			if err := next.prepare(ctx, groups, code); err != nil {
				return err
			}
		}
		var action string
		switch {
		case next == nil:
			action = "destroy"
			if err := syncSettingImages(ctx, code, nil, nil); err != nil {
				return err
			}
			if _, err := db.Table("admin_settings").WhereEq("key", code).Delete(ctx); err != nil {
				return err
			}
			groups = slices.Delete(groups, index, index+1)
		case code == "":
			action = "store"
			groups = append(groups, *next)
		default:
			action = "update"
			if err := next.moveValues(ctx, old); err != nil {
				return err
			}
			groups[index] = *next
		}

		if err := SaveGroup(ctx, definitionsKey, db.NewJSON(groups)); err != nil {
			return err
		}
		return Audit(ctx, r, "setting-groups", action, 0, old, next)
	})
}

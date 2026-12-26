package services

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/models"
)

type OptionGroup struct {
	Name    string
	Kind    string
	Options []Option
}

type Option struct {
	Key     string
	Label   string
	Type    string
	Default any
}

type optionCatalog struct {
	groups []OptionGroup
	fields map[string]Option
	custom map[string]SettingGroup
}

var optionCode = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,95}$`)

func RegisterOptions(r *laravel.Registrar, groups []OptionGroup) error {
	groups = append(groups, builtinOptions()...)
	catalog := &optionCatalog{groups: groups, fields: map[string]Option{}}
	for _, group := range groups {
		if strings.TrimSpace(group.Name) == "" {
			return fmt.Errorf("配置分组名称不能为空")
		}
		for _, field := range group.Options {
			if _, found := catalog.fields[field.Key]; found || !optionCode.MatchString(field.Key) || strings.HasPrefix(field.Key, "site.") || strings.TrimSpace(field.Label) == "" {
				return fmt.Errorf("配置键无效或重复 %q", field.Key)
			}
			if field.Type == "secret" && field.Default != nil {
				return fmt.Errorf("密钥 %q 不能设置代码默认值", field.Key)
			}
			if field.Default == nil {
				if field.Type == "boolean" {
					field.Default = false
				} else {
					field.Default = ""
				}
			}
			if !field.accepts(field.Default) {
				return fmt.Errorf("配置 %q 类型或默认值无效", field.Key)
			}
			catalog.fields[field.Key] = field
		}
	}
	r.Services(catalog)
	return nil
}

func (field Option) accepts(value any) bool {
	switch v := value.(type) {
	case string:
		switch field.Type {
		case "editor", "textarea":
			return len(v) <= 65535
		case "text", "secret", "select", "radio", "image", "file":
			return len(v) <= 8192
		}
	case bool:
		return field.Type == "boolean"
	}
	return false
}

func optionPath(key string) (string, string) {
	group, name, ok := strings.Cut(key, ".")
	if !ok {
		return "custom", key
	}
	return group, name
}

type optionValues map[string]map[string]any

func readOptions(ctx context.Context, keys ...string) (optionValues, error) {
	q := model.Query[models.AdminSetting]().WhereNe("key", "site").WhereNe("key", definitionsKey)
	if len(keys) > 0 {
		q = q.WhereIn("key", keys)
	}
	rows, err := q.Get(ctx)
	if err != nil {
		return nil, err
	}
	data := optionValues{}
	for _, row := range rows {
		data[row.Key] = row.Val.V
	}
	return data, nil
}

func (values optionValues) value(field Option) any {
	group, name := optionPath(field.Key)
	value, exists := values[group][name]
	if !exists {
		return field.Default
	}
	// 旧版自定义配置将布尔值保存为文本。
	if field.Type == "boolean" {
		return value == true || value == "true"
	}
	return value
}

func (values optionValues) text(ctx context.Context, field Option) (string, error) {
	text, _ := values.value(field).(string)
	if field.Type == "secret" && text != "" {
		return crypt.DecryptString(ctx, text)
	}
	return text, nil
}

func OptionValue[T string | bool](ctx context.Context, key string) (T, error) {
	var zero T
	field, ok := laravel.ServicesOf[*optionCatalog](ctx).fields[key]
	if !ok {
		catalog, err := optionDefinitions(ctx)
		if err != nil {
			return zero, err
		}
		field, ok = catalog.fields[key]
	}
	if !ok {
		return zero, fmt.Errorf("配置项 %q 未注册", key)
	}
	group, _ := optionPath(key)
	data, err := readOptions(ctx, group)
	if err != nil {
		return zero, err
	}
	value := data.value(field)
	if field.Type == "secret" {
		value, err = data.text(ctx, field)
		if err != nil {
			return zero, err
		}
	}
	v, ok := value.(T)
	if !ok {
		return zero, fmt.Errorf("配置项 %q 类型不匹配", key)
	}
	return v, nil
}

func OptionStrings(ctx context.Context, group string) (map[string]string, error) {
	data, err := readOptions(ctx, group)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	catalog := laravel.ServicesOf[*optionCatalog](ctx)
	if !catalog.reserved(group) {
		catalog, err = optionDefinitions(ctx)
		if err != nil {
			return nil, err
		}
	}
	for _, field := range catalog.fields {
		if key, name := optionPath(field.Key); key == group && field.Type != "boolean" {
			out[name], err = data.text(ctx, field)
			if err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func OptionGroups(ctx context.Context) ([]map[string]any, error) {
	c, err := optionDefinitions(ctx)
	if err != nil {
		return nil, err
	}
	data, err := readOptions(ctx)
	if err != nil {
		return nil, err
	}
	var result []map[string]any
	for _, g := range c.groups {
		options := make([]map[string]any, 0, len(g.Options))
		for _, item := range g.Options {
			f := c.fields[item.Key]
			value := data.value(f)
			view := map[string]any{"key": f.Key, "label": f.Label, "type": f.Type}
			if f.Type == "secret" {
				view["configured"] = value != ""
			} else {
				view["value"] = value
			}
			options = append(options, view)
		}
		row := map[string]any{"name": g.Name, "kind": g.Kind, "options": options}
		if group, ok := c.custom[g.Kind]; ok {
			row["definition"] = group
		}
		result = append(result, row)
	}
	return result, nil
}

func UpdateOptions(r *web.Request, values map[string]any, revision string) error {
	return ChangeDirectory(r, func(ctx context.Context) error {
		c, err := optionDefinitions(ctx)
		if err != nil {
			return err
		}
		data, err := readOptions(ctx)
		if err != nil {
			return err
		}
		before, after := map[string]any{}, map[string]any{}
		changed := map[string]bool{}
		for key, value := range values {
			group, name := optionPath(key)
			if g, online := c.custom[group]; online {
				if err := g.checkRevision(revision); err != nil {
					return err
				}
			}
			field, ok := c.fields[key]
			if value == nil && field.Type != "boolean" {
				value = ""
			}
			if !ok || !field.accepts(value) {
				return web.Errorf(422, "配置项未注册或值类型、长度无效")
			}
			if field.Type == "editor" {
				value = settingHTML.Sanitize(value.(string))
			}
			if field.Type == "select" || field.Type == "radio" {
				for _, f := range c.custom[group].Fields {
					if f.Key == name && !f.allowed(value.(string)) {
						return web.Errorf(422, "请选择有效的选项")
					}
				}
			}
			old := data.value(field)
			if field.Type == "secret" {
				if strings.TrimSpace(value.(string)) == "" {
					continue
				}
				before[key], after[key] = old != "", "已更新"
				value, err = crypt.EncryptString(ctx, value.(string))
				if err != nil {
					return err
				}
			} else {
				if old == value {
					continue
				}
				before[key], after[key] = old, value
			}
			if data[group] == nil {
				data[group] = map[string]any{}
			}
			data[group][name] = value
			changed[group] = true
		}
		if len(changed) == 0 {
			return nil
		}
		if err := validateOptions(ctx, data, changed, before); err != nil {
			return err
		}
		for group := range changed {
			for _, f := range c.fields {
				if k, name := optionPath(f.Key); k == group {
					data[k][name] = data.value(f)
				}
			}
			if err := SaveGroup(ctx, group, db.NewJSON(data[group])); err != nil {
				return err
			}
		}
		return Audit(ctx, r, "settings", "update_options", 0, before, after)
	})
}

package services

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/support/telegram"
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
	groups   []OptionGroup
	fields   map[string]Option
	custom   map[string]SettingGroup
	telegram map[string]TelegramGroup
}

var optionCode = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,95}$`)

func RegisterOptions(r *laravel.Registrar, groups []OptionGroup, extra ...TelegramGroup) error {
	bot, events, err := telegramOptions(extra)
	if err != nil {
		return err
	}
	groups = append(groups, builtinOptions(bot)...)
	catalog := &optionCatalog{groups: groups, fields: map[string]Option{}, telegram: events}
	paths := map[string]bool{}
	for _, group := range groups {
		if strings.TrimSpace(group.Name) == "" {
			return fmt.Errorf("配置分组名称不能为空")
		}
		for _, field := range group.Options {
			// A bare key and custom.<key> point to the same stored value.
			prefix, name := optionPath(field.Key)
			path := prefix + "." + name
			if paths[path] || !optionCode.MatchString(field.Key) || prefix == "site" || strings.TrimSpace(field.Label) == "" {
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
			paths[path] = true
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
		case "text", "secret", "select", "radio", "image", "file", "telegram_group", "telegram_events":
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
	if data, ok := ctx.Value(testOptions{}).(optionValues); ok {
		return data, nil
	}
	q := model.Query[models.AdminSetting]().WhereNe("key", "site").WhereNe("key", definitionsKey).WhereNe("key", SecurityKey)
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
	return value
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
			out[name], _ = data.value(field).(string)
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
			if f.Type == "telegram_events" {
				view["choices"] = c.telegram[strings.TrimSuffix(f.Key, "_events")].Events
			}
			if f.Type == "telegram_group" {
				view["multiple"] = c.telegram[f.Key].Multiple
				titles, _ := data["telegram"]["titles"].(map[string]any)
				choices := []telegram.Chat{}
				for id := range strings.SplitSeq(value.(string), ",") {
					if name, ok := titles[id].(string); ok {
						choices = append(choices, telegram.Chat{ID: id, Title: name})
					}
				}
				view["choices"] = choices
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

type optionChanges struct {
	before, after map[string]any
	groups        map[string]bool
}

func (data optionValues) apply(ctx context.Context, c *optionCatalog, values map[string]any, revision string, testing bool) (*optionChanges, error) {
	before, after := map[string]any{}, map[string]any{}
	changed := map[string]bool{}
	for key, value := range values {
		group, name := optionPath(key)
		if g, online := c.custom[group]; online {
			if err := g.checkRevision(revision); err != nil {
				return nil, err
			}
		}
		field, ok := c.fields[key]
		if value == nil && field.Type != "boolean" {
			value = ""
		}
		if !ok || !field.accepts(value) {
			return nil, web.Errorf(422, "配置项未注册或值类型、长度无效")
		}
		if field.Type == "editor" {
			value = settingHTML.Sanitize(value.(string))
		}
		if field.Type == "select" || field.Type == "radio" {
			for _, f := range c.custom[group].Fields {
				if f.Key == name && !f.allowed(value.(string)) {
					return nil, web.Errorf(422, "请选择有效的选项")
				}
			}
		}
		if group == "telegram" && field.Type != "boolean" {
			v, err := c.telegramValue(field, value.(string))
			if err != nil {
				return nil, err
			}
			value = v
		}
		old := data.value(field)
		if field.Type == "secret" {
			if strings.TrimSpace(value.(string)) == "" {
				continue
			}
			before[key], after[key] = old != "", "已更新"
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
	if err := validateOptions(ctx, data, changed, before, testing); err != nil {
		return nil, err
	}
	return &optionChanges{before, after, changed}, nil
}

type testOptions struct{}

// TestOptions applies a form to this request only. Storage and mail use their normal transports.
func TestOptions(r *web.Request, kind string, values map[string]any) (context.Context, error) {
	if len(values) == 0 {
		return r, nil
	}
	if !models.CurrentUser(r).Can("admin.settings.update") {
		return nil, web.Errorf(403, "无权修改配置")
	}
	for key := range values {
		group, _ := optionPath(key)
		if key != kind+".driver" && !(kind == "mail" && group == "smtp" || kind == "storage" && slices.Contains(cloudDrivers, group)) {
			return nil, web.Errorf(422, "配置组无效")
		}
	}
	data, err := readOptions(r)
	if err != nil {
		return nil, err
	}
	if _, err := data.apply(r, laravel.ServicesOf[*optionCatalog](r), values, "", true); err != nil {
		return nil, err
	}
	return context.WithValue(r, testOptions{}, data), nil
}

type OptionsInput struct {
	Revision      string          `json:"revision"`
	Values        map[string]any  `json:"values"`
	TelegramChats []telegram.Chat `json:"telegram_chats"`
}

func UpdateOptions(r *web.Request, input OptionsInput) error {
	return ChangeDirectory(r, func(ctx context.Context) error {
		c, err := optionDefinitions(ctx)
		if err != nil {
			return err
		}
		data, err := readOptions(ctx)
		if err != nil {
			return err
		}
		change, err := data.apply(ctx, c, input.Values, input.Revision, false)
		if err != nil {
			return err
		}
		// 群名只用于回显，接收范围始终以已选 ID 为准。
		if group := data["telegram"]; group != nil && (change.groups["telegram"] || len(input.TelegramChats) > 0) {
			old, _ := group["titles"].(map[string]any)
			names := make(map[string]string, len(input.TelegramChats))
			for _, chat := range input.TelegramChats {
				if chat.ID != "" && chat.Title != "" && len(chat.Title) <= 1024 {
					names[chat.ID] = chat.Title
				}
			}
			titles := map[string]any{}
			for _, id := range c.telegramChats(group) {
				previous, _ := old[id].(string)
				if name := cmp.Or(names[id], previous); name != "" {
					titles[id] = name
				}
			}
			if !maps.Equal(old, titles) {
				group["titles"] = titles
				change.before["telegram.titles"], change.after["telegram.titles"] = old, titles
				change.groups["telegram"] = true
			}
		}
		if len(change.groups) == 0 {
			return nil
		}
		for group := range change.groups {
			images := map[string]string{}
			for _, f := range c.fields {
				if k, name := optionPath(f.Key); k == group {
					data[k][name] = data.value(f)
					if f.Type == "image" || f.Type == "editor" {
						images[name] = f.Type
					}
				}
			}
			if len(images) > 0 {
				if err := syncSettingImages(ctx, group, data[group], images); err != nil {
					return err
				}
			}
			if err := SaveGroup(ctx, group, db.NewJSON(data[group])); err != nil {
				return err
			}
		}
		return Audit(ctx, r, "settings", "update_options", 0, change.before, change.after)
	})
}

package services

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/web"
)

var telegramChat = regexp.MustCompile(`^(-?[1-9][0-9]{0,18}|@[a-zA-Z0-9_]{1,63})$`)

// TelegramGroup adds a destination and its selectable events to the bot settings.
type TelegramGroup struct {
	Key, Label string
	Multiple   bool
	Events     []Choice
}

func (g TelegramGroup) has(event string) bool {
	return slices.ContainsFunc(g.Events, func(e Choice) bool { return e.Value == event })
}

func telegramOptions(extra []TelegramGroup) (OptionGroup, map[string]TelegramGroup, error) {
	bot := OptionGroup{Kind: "telegram", Name: "Telegram", Options: []Option{
		{"telegram.enabled", "启用机器人", "boolean", false},
		{"telegram.token", "机器人 Token", "secret", nil},
	}}
	ops := TelegramGroup{Key: "chats", Label: "运维通知群", Multiple: true, Events: []Choice{
		{Value: "security", Label: "安全审计"},
		{Value: "tasks", Label: "定时任务告警"},
		{Value: "queues", Label: "队列告警"},
	}}
	groups := map[string]TelegramGroup{}
	for _, group := range append([]TelegramGroup{ops}, extra...) {
		if !settingCode.MatchString(group.Key) || group.Key == "titles" || len(group.Events) == 0 {
			return bot, nil, fmt.Errorf("Telegram 通知群定义无效 %q", group.Key)
		}
		var events []string
		for _, event := range group.Events {
			if !settingCode.MatchString(event.Value) || strings.TrimSpace(event.Label) == "" || slices.Contains(events, event.Value) {
				return bot, nil, fmt.Errorf("Telegram 推送内容无效或重复 %q", event.Value)
			}
			events = append(events, event.Value)
		}
		key := "telegram." + group.Key
		bot.Options = append(bot.Options,
			Option{key, group.Label, "telegram_group", ""},
			Option{key + "_events", "推送内容", "telegram_events", strings.Join(events, ",")},
		)
		groups[key] = group
	}
	return bot, groups, nil
}

func (c *optionCatalog) telegramValue(field Option, value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || field.Key == "telegram.token" {
		return value, nil
	}
	if field.Type == "telegram_group" && !c.telegram[field.Key].Multiple {
		id, err := strconv.ParseInt(value, 10, 64)
		if err != nil || id >= 0 {
			return "", web.Errorf(422, "请填写带负号的群组 ID")
		}
		return strconv.FormatInt(id, 10), nil
	}
	var selected []string
	for item := range strings.SplitSeq(strings.ReplaceAll(value, "，", ","), ",") {
		item = strings.ToLower(strings.TrimSpace(item))
		if item == "" || slices.Contains(selected, item) {
			continue
		}
		if field.Type == "telegram_events" {
			if !c.telegram[strings.TrimSuffix(field.Key, "_events")].has(item) {
				return "", web.Errorf(422, "请选择有效的推送内容")
			}
		} else if !telegramChat.MatchString(item) {
			return "", web.Errorf(422, "请填写有效的群 ID，多个群用逗号分隔")
		}
		selected = append(selected, item)
	}
	return strings.Join(selected, ","), nil
}

func (c *optionCatalog) telegramChats(bot map[string]any) []string {
	var chats []string
	for _, group := range c.telegram {
		ids, _ := bot[group.Key].(string)
		for id := range strings.SplitSeq(ids, ",") {
			if id != "" && !slices.Contains(chats, id) {
				chats = append(chats, id)
			}
		}
	}
	return chats
}

// TelegramTestChats permits manual tests only for saved recipients.
func TelegramTestChats(ctx context.Context) ([]string, error) {
	data, err := readOptions(db.From(ctx).Writer().Context(ctx), "telegram")
	if err != nil || data["telegram"]["enabled"] != true {
		return nil, err
	}
	return laravel.ServicesOf[*optionCatalog](ctx).telegramChats(data["telegram"]), nil
}

// TelegramTargets returns the destinations subscribed to a registered event.
func TelegramTargets(ctx context.Context, group, event string) ([]string, error) {
	c := laravel.ServicesOf[*optionCatalog](ctx)
	key := "telegram." + group
	if !c.telegram[key].has(event) {
		return nil, fmt.Errorf("未注册的 Telegram 推送 %s.%s", group, event)
	}
	data, err := readOptions(db.From(ctx).Writer().Context(ctx), "telegram")
	bot := data["telegram"]
	ids, _ := bot[group].(string)
	if err != nil || bot["enabled"] != true || ids == "" {
		return nil, err
	}
	selected, _ := data.value(c.fields[key+"_events"]).(string)
	if !slices.Contains(strings.Split(selected, ","), event) {
		return nil, nil
	}
	ids, err = c.telegramValue(c.fields[key], ids)
	if err != nil {
		return nil, err
	}
	return strings.Split(ids, ","), nil
}

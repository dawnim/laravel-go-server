package telegram

import (
	"context"
	"fmt"
	"html"
	"log/slog"
	"strconv"
	"strings"
	"time"
	"unicode"

	"go.laravel.com/cache"
	"go.laravel.com/config"
)

type Handler func(context.Context, Event) error

// Commands are registered without the leading slash. Callbacks match the exact button data.
type Handlers struct {
	Commands  map[string]Handler
	Callbacks map[string]Handler
}

type Event struct {
	UpdateID, MessageID, ThreadID int64
	UserID, BotID                 int64
	ChatID, ChatType              string
	Username, BotUsername, Args   string
}

// Reply pins the response to the original bot, chat and topic, even if settings change.
func (e Event) Reply(ctx context.Context, msg Message) (int64, error) {
	msg.ThreadID = e.ThreadID
	return enqueue(ctx, strconv.FormatInt(e.BotID, 10), e.ChatID, msg)
}

// Identity returns HTML with copyable IDs. UserID always identifies the sender or button clicker.
func (e Event) Identity() string {
	text := fmt.Sprintf("飞机编号: <code>%d</code>", e.UserID)
	if e.Username != "" {
		text += "\n飞机账号: @" + html.EscapeString(e.Username)
	}
	if e.ChatType != "private" {
		text += "\n群组编号: <code>" + e.ChatID + "</code>"
		if e.ThreadID != 0 {
			text += fmt.Sprintf("\n话题编号: <code>%d</code>", e.ThreadID)
		}
	}
	return text + fmt.Sprintf("\n➖➖➖➖➖➖➖➖\n机器人编号: <tg-spoiler>%d</tg-spoiler>", e.BotID)
}

const (
	lookupButton = "main:query_tg_id"
	pickUsers    = 1001
	pickGroup    = 2001
	pickChannel  = 2002
)

func (h Handlers) handle(ctx context.Context, me botUser, u update) error {
	m := u.Message
	if u.Callback != nil {
		m = u.Callback.Message
	}
	if m == nil || m.Chat.Type == "channel" {
		return nil
	}
	from := m.From
	if u.Callback != nil {
		from = u.Callback.From
	}
	if from.ID == 0 || from.IsBot {
		return nil
	}
	e := Event{
		UpdateID: u.ID, MessageID: m.ID, ThreadID: m.ThreadID,
		ChatID: strconv.FormatInt(m.Chat.ID, 10), ChatType: m.Chat.Type,
		UserID: from.ID, Username: from.Username, BotID: me.ID, BotUsername: me.Username,
	}

	if q := u.Callback; q != nil {
		if fn := h.Callbacks[q.Data]; fn != nil {
			return fn(ctx, e)
		}
		if q.Data == lookupButton {
			return e.lookup(ctx)
		}
		return nil
	}
	if m.UsersShared != nil || m.ChatShared != nil {
		return e.shared(ctx, m)
	}
	text := strings.TrimSpace(m.Text)
	name, slash := strings.CutPrefix(text, "/")
	if !slash && text != "start" {
		return nil
	}
	if i := strings.IndexFunc(name, unicode.IsSpace); i >= 0 {
		e.Args = strings.TrimSpace(name[i:])
		name = name[:i]
	}
	command, target, directed := strings.Cut(name, "@")
	if directed && !strings.EqualFold(target, me.Username) {
		return nil
	}
	if fn := h.Commands[command]; fn != nil {
		return fn(ctx, e)
	}
	switch command {
	case "start":
		text := "欢迎使用 <b>" + html.EscapeString(config.From(ctx).App.Name) + "</b> 机器人!"
		if e.ChatType == "private" {
			text += fmt.Sprintf("\n➖➖➖➖➖➖➖➖\n%s(%d), 你好!", html.EscapeString(from.FirstName), e.UserID)
		}
		_, err := e.Reply(ctx, Message{Text: text, ParseMode: "HTML",
			Keyboard: [][]Button{{{Text: "✈️查飞机号", CallbackData: lookupButton}}}})
		return err
	case "my":
		return e.my(ctx, "")
	}
	return nil
}

func (e Event) my(ctx context.Context, note string) error {
	text := e.Identity() + note + "\n➖➖➖➖➖➖➖➖\n⏰ 该消息2分钟自动删除."
	_, err := e.Reply(ctx, Message{Text: text, ParseMode: "HTML", TTL: 120})
	return err
}

func (e Event) lookup(ctx context.Context) error {
	if e.ChatType != "private" {
		return e.my(ctx, "\n➖➖➖➖➖➖➖➖\n如需查别人飞机, 群组, 频道请私聊我.")
	}
	e.clearPrompt(ctx)
	id, err := e.Reply(ctx, Message{
		Text: "请点击下方按钮选择个人, 群组或频道.",
		ReplyKeyboard: [][]ReplyButton{{
			{Text: "查询个人ID", RequestUsers: &RequestUsers{RequestID: pickUsers}},
			{Text: "查询群组ID", RequestChat: &RequestChat{RequestID: pickGroup}},
			{Text: "查询频道ID", RequestChat: &RequestChat{RequestID: pickChannel, ChatIsChannel: true}},
		}},
	})
	if err != nil {
		return err
	}
	if err := cache.Put(ctx, e.promptKey(), id, 10*time.Minute); err != nil {
		slog.WarnContext(ctx, "无法记录 Telegram 查询提示", "update_id", e.UpdateID)
	}
	return nil
}

func (e Event) shared(ctx context.Context, m *messageUpdate) error {
	if e.ChatType != "private" {
		return nil
	}
	var text string
	if users := m.UsersShared; users != nil && users.RequestID == pickUsers && len(users.Users) > 0 {
		ids := make([]string, len(users.Users))
		for i, user := range users.Users {
			ids[i] = strconv.FormatInt(user.ID, 10)
		}
		text = "个人ID: " + strings.Join(ids, ",")
	}
	if chat := m.ChatShared; chat != nil {
		switch chat.RequestID {
		case pickGroup:
			text = fmt.Sprintf("群组ID: %d", chat.ID)
		case pickChannel:
			text = fmt.Sprintf("频道ID: %d", chat.ID)
		}
	}
	if text == "" {
		return nil
	}
	_, err := e.Reply(ctx, Message{Text: text, RemoveKeyboard: true})
	if err != nil {
		return err
	}
	e.clearPrompt(ctx)
	return nil
}

func (e Event) promptKey() string {
	return fmt.Sprintf("%s%d:prompt:%s:%d", keyPrefix, e.BotID, e.ChatID, e.ThreadID)
}

// 提示清理失败不应触发已入队回复的重发。
func (e Event) clearPrompt(ctx context.Context) {
	id, ok, err := cache.Pull[int64](ctx, e.promptKey())
	if err == nil && ok {
		err = Delete(ctx, id)
	}
	if err != nil {
		slog.WarnContext(ctx, "无法清理 Telegram 查询提示", "update_id", e.UpdateID)
	}
}

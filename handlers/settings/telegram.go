package settings

import (
	"context"
	"slices"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
	"github.com/dawnim/laravel-go-server/support/telegram"
)

func TelegramChats(r *web.Request) *web.Response {
	input, err := r.Bind[struct {
		Token string `json:"token"`
	}]()
	if err != nil {
		return web.Fail(err)
	}
	token := strings.TrimSpace(input.Token)
	if token == "" {
		token, err = services.OptionValue[string](r, "telegram.token")
		if err != nil {
			return web.Fail(err)
		}
	}
	list, err := telegram.DiscoverChats(r, token)
	if err != nil {
		return handlers.Error(422, err.Error())
	}
	return handlers.OK(list).WithHeader("Cache-Control", "no-store")
}

func TestTelegram(r *web.Request) *web.Response {
	input, err := r.Bind[struct {
		ChatID string `json:"chat_id"`
	}]()
	if err != nil {
		return web.Fail(err)
	}
	var id int64
	err = db.Transaction(r, func(ctx context.Context) error {
		chats, err := services.TelegramTestChats(ctx)
		if err != nil {
			return err
		}
		if !slices.Contains(chats, input.ChatID) {
			return web.Errorf(422, "请启用机器人并选择已保存的群组")
		}
		site, err := services.Settings(ctx)
		if err != nil {
			return err
		}
		id, err = telegram.Send(ctx, input.ChatID, telegram.Message{Text: site.Title + " · Telegram 测试消息\n此群可以正常接收消息。"})
		if err != nil {
			return err
		}
		return services.Audit(ctx, r, "settings", "test-telegram", id, nil, input)
	})
	return handlers.Result(map[string]int64{"id": id}, err)
}

func TelegramStatus(r *web.Request) *web.Response {
	id, err := handlers.ID(r)
	if err != nil {
		return web.Fail(err)
	}
	// 仅允许查看当前管理员刚刚发起的测试，不暴露业务消息。
	status, err := db.Table("admin_telegram_messages as m").Join("admin_operation_logs as l", "l.resource_id", "=", "m.id").
		WhereEq("m.id", id).WhereEq("l.user_id", models.CurrentUser(r).ID).WhereEq("l.resource", "settings").
		WhereEq("l.action", "test-telegram").WhereGe("l.created_at", date.Now(r).Unix()-300).Value[string](r, "m.status")
	if db.IsNotFound(err) {
		return handlers.Error(404, "测试记录不存在或已过期")
	}
	return handlers.Result(map[string]string{"status": status}, err)
}

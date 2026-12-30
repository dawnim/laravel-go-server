// Package telegram handles bot commands and queues outgoing messages for the serial worker.
package telegram

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"github.com/dawnim/laravel-go-server/models"
)

const Queue = "telegram"

// Message carries text or one media URL/file_id with Text as its caption.
type Message = models.TelegramContent
type Button = models.TelegramButton
type ReplyButton = models.TelegramReplyButton
type RequestUsers = models.TelegramRequestUsers
type RequestChat = models.TelegramRequestChat

type bot struct {
	Enabled bool   `json:"enabled"`
	Token   string `json:"token"`
	id      string
}

var tokenPattern = regexp.MustCompile(`^[1-9][0-9]{0,18}:[a-zA-Z0-9_-]+$`)
var errDisabled = errors.New("请在系统设置中启用 Telegram 机器人")

type apiClient struct{ *http.Client }

func ValidToken(token string) bool {
	return tokenPattern.MatchString(token)
}

func Supported(cfg *config.Config) bool {
	driver := cfg.Queue.Connections[cfg.Queue.Default].Driver
	return (driver == "redis" || driver == "database") && (cfg.Cache.Store == "redis" || cfg.Cache.Store == "database")
}

func Register(r *laravel.Registrar) (bool, error) {
	r.Services(apiClient{&http.Client{
		Timeout:       12 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}})
	r.Jobs(delivery{})
	cfg := r.Config()
	if cfg.Queue.Connections[cfg.Queue.Default].Queue == Queue || cfg.Broadcasting.Queue == Queue {
		return false, errors.New("telegram 仅供机器人独立消费，请勿用作默认队列或广播队列")
	}
	return Supported(cfg), nil
}

// 每次从主库读取，常驻进程也能立即使用新令牌。
func loadBot(ctx context.Context) (bot, error) {
	ctx = db.From(ctx).Writer().Context(ctx)
	row, err := db.Table("admin_settings").WhereEq("key", Queue).Value[db.JSON[bot]](ctx, "val")
	if err != nil && !db.IsNotFound(err) {
		return bot{}, err
	}
	b := row.V
	if !b.Enabled || b.Token == "" {
		return bot{}, errDisabled
	}
	if !Supported(config.From(ctx)) {
		return bot{}, errors.New("Telegram 需要使用 Redis 或数据库队列和共享缓存")
	}
	b.id, _, _ = strings.Cut(b.Token, ":")
	return b, nil
}

// Send returns a local message ID immediately. Use it for Edit, Delete or DeleteAfter.
func Send(ctx context.Context, chatID string, msg Message) (int64, error) {
	b, err := loadBot(ctx)
	if err != nil {
		return 0, err
	}
	return enqueue(ctx, b.id, chatID, msg)
}

func enqueue(ctx context.Context, botID, chatID string, msg Message) (int64, error) {
	chatID = strings.TrimSpace(chatID)
	if chatID == "" || len(chatID) > 64 {
		return 0, errors.New("请指定 Telegram 会话")
	}
	if err := validate(msg); err != nil {
		return 0, err
	}
	row := models.AdminTelegramMessage{BotID: botID, ChatID: chatID, Payload: db.NewJSON(msg), Status: "pending", Version: 1}
	if err := model.Create(ctx, &row); err != nil {
		return 0, err
	}
	_, err := queue.Dispatch(ctx, delivery{ID: row.ID, Version: row.Version})
	return row.ID, err
}

// Edit replaces the text or caption and the inline keyboard, keeping the original media.
func Edit(ctx context.Context, id int64, msg Message) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		row, err := model.Query[models.AdminTelegramMessage]().LockForUpdate().Find(ctx, id)
		if err != nil {
			return err
		}
		b, err := loadBot(ctx)
		if err != nil {
			return err
		}
		if row.BotID != b.id || row.Status == "deleting" || row.Status == "deleted" {
			return errors.New("不能编辑其他机器人或已删除的消息")
		}
		content := &row.Payload.V
		if content.HasReplyKeyboard() || msg.HasReplyKeyboard() {
			return errors.New("回复键盘只能通过新消息发送或移除")
		}
		content.Text, content.ParseMode, content.Keyboard = msg.Text, msg.ParseMode, msg.Keyboard
		if err = validate(*content); err != nil {
			return err
		}
		row.Status = "pending"
		row.Version++
		if err = model.Save(ctx, &row); err != nil {
			return err
		}
		_, err = queue.Dispatch(ctx, delivery{ID: id, Version: row.Version})
		return err
	})
}

func Delete(ctx context.Context, id int64) error {
	return DeleteAfter(ctx, id, 0)
}

// DeleteAfter schedules deletion relative to now, without blocking the worker.
func DeleteAfter(ctx context.Context, id int64, delay time.Duration) error {
	if delay < 0 || delay >= 48*time.Hour {
		return errors.New("Telegram 删除延时须在 0 至 48 小时以内")
	}
	if _, err := loadBot(ctx); err != nil {
		return err
	}
	_, err := queue.Delay(delay).Dispatch(ctx, delivery{ID: id, Remove: true})
	return err
}

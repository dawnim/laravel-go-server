package telegram

import (
	"context"
	"errors"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/rate"

	"github.com/dawnim/laravel-go-server/models"
)

const keyPrefix = "admin:telegram:"

type delivery struct {
	ID      int64 `json:"id"`
	Version int64 `json:"version,omitzero"`
	Remove  bool  `json:"remove,omitempty"`
}

func (delivery) JobOptions() queue.Options {
	return queue.Options{Queue: Queue, Timeout: 20 * time.Second, RetryFor: 72 * time.Hour, MaxErrors: 1}
}

func (j delivery) Handle(ctx context.Context) error {
	if queue.AttemptOf(ctx).Queue() != Queue {
		return errors.New("Telegram 仅允许通过已配置的独立队列投递")
	}
	// admin:start 独占串行进程。手动启动额外 worker 时也不能并发请求。
	lock := cache.Lock(keyPrefix+"worker", 30*time.Second)
	ok, err := lock.Acquire(ctx)
	if err != nil {
		return err
	}
	if !ok {
		return queue.Release(time.Second)
	}
	defer lock.Release(context.WithoutCancel(ctx))

	ctx = db.From(ctx).Writer().Context(ctx)
	row, err := model.Find[models.AdminTelegramMessage](ctx, j.ID)
	if err != nil {
		return err
	}
	if row.Status == "deleted" {
		return queue.Delete()
	}
	// 旧任务和手动重试都不能代发新版本。
	if !j.Remove && (j.Version != row.Version || row.Status != "pending" && row.Status != "failed") {
		return queue.Delete()
	}
	q := db.Table("admin_telegram_messages").WhereEq("id", j.ID)
	current := q.WhereEq("version", row.Version)
	failed := func(err error) error {
		if j.Remove {
			return err
		}
		_, saveErr := current.Update(ctx, db.Values{"status": "failed", "updated_at": date.Now(ctx).Unix()})
		return errors.Join(err, saveErr)
	}
	b, err := loadBot(ctx)
	if err == nil && row.BotID != b.id {
		err = errors.New("Telegram 机器人与消息不匹配")
	}
	if err != nil {
		return failed(err)
	}
	deleted := func() error {
		_, err := q.Update(ctx, db.Values{"status": "deleted", "payload": db.NewJSON(Message{}), "updated_at": date.Now(ctx).Unix()})
		return err
	}
	action := "send"
	switch {
	case j.Remove && row.MessageID == 0:
		return deleted()
	case j.Remove:
		if row.Status != "deleting" {
			if _, err = q.Update(ctx, db.Values{"status": "deleting", "updated_at": date.Now(ctx).Unix()}); err != nil {
				return err
			}
		}
		action = "delete"
	case row.MessageID != 0:
		action = "edit"
	}

	chat := keyPrefix + b.id + ":" + strings.ToLower(row.ChatID)
	if err := b.throttle(ctx, chat, row.ChatID); err != nil {
		return err
	}
	msg := row.Payload.V
	remoteID, wait, err := call(ctx, laravel.ServicesOf[apiClient](ctx).Client, b.Token, row.ChatID, row.MessageID, action, msg)
	if wait > 0 {
		if err := cache.Put(ctx, chat, date.Now(ctx).Add(wait).UnixMilli(), wait+time.Second); err != nil {
			return err
		}
		return queue.Release(wait)
	}
	if err != nil {
		return failed(err)
	}
	if j.Remove {
		return deleted()
	}
	// 请求期间可能收到新编辑。始终记住远端编号，只清除已送达的那个版本。
	content := Message{
		Photo: msg.Photo, Video: msg.Video, Document: msg.Document,
		ReplyKeyboard: msg.ReplyKeyboard, RemoveKeyboard: msg.RemoveKeyboard,
	}
	n, err := current.Update(ctx, db.Values{"message_id": remoteID, "status": "sent", "payload": db.NewJSON(content), "updated_at": date.Now(ctx).Unix()})
	if err == nil && n == 0 && action == "send" {
		_, err = q.Update(ctx, db.Values{"message_id": remoteID})
	}
	// 以实际发送成功为起点，排队、限流和后续编辑均不改变保留时长。
	if err == nil && action == "send" && msg.TTL > 0 {
		return DeleteAfter(ctx, j.ID, time.Duration(msg.TTL)*time.Second)
	}
	return err
}

func (b *bot) throttle(ctx context.Context, chat, chatID string) error {
	until, _, err := cache.Get[int64](ctx, chat)
	if err != nil {
		return err
	}
	if wait := time.UnixMilli(until).Sub(date.Now(ctx)); wait > 0 {
		return queue.Release(wait)
	}
	interval := time.Second
	if strings.HasPrefix(chatID, "-") || strings.HasPrefix(chatID, "@") {
		interval = 3 * time.Second
	}
	if _, err := rate.Attempt(ctx, chat, rate.Per(1, interval)); err != nil {
		return err
	}
	// 单个会话限流时让出队列。全局间隔最多 40ms，直接等到下个发送时刻。
	global, limit := keyPrefix+b.id, rate.Per(1, 40*time.Millisecond)
	if _, err := rate.Check(ctx, global, limit); err != nil {
		throttle, ok := errors.AsType[*rate.TooManyAttemptsError](err)
		if !ok {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(throttle.RetryAfter):
		}
	}
	return rate.Hit(ctx, global, limit)
}

package telegram

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
)

const (
	PollLock     = keyPrefix + "poll"
	PollOwnerEnv = "ADMIN_TELEGRAM_POLL_OWNER"
)

var ErrWebhook = errors.New("机器人已绑定 Webhook，暂停长轮询")

// 扩展处理器的错误可能包含消息正文或凭据。控制台只显示更新编号。
type updateError struct {
	id    int64
	cause error
}

func (e updateError) Error() string { return fmt.Sprintf("处理 Telegram 更新 %d 失败", e.id) }
func (e updateError) Unwrap() error { return e.cause }

// PollingRevision changes only when the bot is enabled, disabled or its token changes.
func PollingRevision(ctx context.Context) ([32]byte, error) {
	b, err := loadBot(ctx)
	if errors.Is(err, errDisabled) {
		return [32]byte{}, nil
	}
	if err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256([]byte(b.Token)), nil
}

// Poll consumes updates for a dedicated bot. Only the serial worker sends messages.
func (h Handlers) Poll(ctx context.Context) error {
	parent := os.Getppid()
	b, err := loadBot(ctx)
	if err != nil {
		return err
	}
	key := keyPrefix + b.id
	owner := os.Getenv(PollOwnerEnv)
	var lock *cache.AtomicLock
	var ok bool
	if owner != "" {
		// 托管时由父进程续租。子进程退出后，父进程可以直接重启或释放。
		lock = cache.RestoreLock(PollLock, owner)
		ok, err = lock.IsOwned(ctx)
	} else {
		lock = cache.Lock(PollLock, time.Minute)
		ok, err = lock.Acquire(ctx)
	}
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("Telegram 正在接收更新或获取群组，请勿重复启动")
	}
	if owner == "" {
		defer lock.Release(context.WithoutCancel(ctx))
	}

	client := laravel.ServicesOf[apiClient](ctx).Client
	var info webhookInfo
	if _, err := request(ctx, client, b.Token, "getWebhookInfo", struct{}{}, &info); err != nil {
		return err
	}
	if info.URL != "" {
		return ErrWebhook
	}
	var me botUser
	if _, err := request(ctx, client, b.Token, "getMe", struct{}{}, &me); err != nil {
		return err
	}
	// 仅同步默认菜单，保留业务命令和按语言、会话单独配置的菜单。
	type command struct {
		Name        string `json:"command"`
		Description string `json:"description"`
	}
	var current []command
	if _, err = request(ctx, client, b.Token, "getMyCommands", struct{}{}, &current); err == nil {
		menu := []command{{"start", "开始使用机器人"}, {"my", "获取我的信息"}}
		for _, cmd := range current {
			if cmd.Name != "start" && cmd.Name != "my" && (cmd.Name != "id" || h.Commands["id"] != nil) {
				menu = append(menu, cmd)
			}
		}
		if !slices.Equal(menu, current) {
			_, err = request(ctx, client, b.Token, "setMyCommands", map[string][]command{"commands": menu}, nil)
		}
	}
	if err != nil {
		slog.WarnContext(ctx, "Telegram 命令菜单同步失败", "error", err)
	}
	groups, err := knownGroups(ctx, key)
	if err != nil {
		return err
	}
	offset, _, err := cache.Get[int64](ctx, key+":offset")
	if err != nil {
		return err
	}
	for ctx.Err() == nil {
		// 父进程被强制终止时，在租约到期前退出，不再发起下一次长轮询。
		if owner != "" && os.Getppid() != parent {
			return nil
		}
		var updates []update
		params := map[string]int64{"offset": offset, "timeout": 7, "limit": 20}
		wait, err := request(ctx, client, b.Token, "getUpdates", params, &updates)
		if ctx.Err() != nil {
			return nil
		}
		if err == errUnavailable {
			wait = 3 * time.Second
		} else if err != nil && wait == 0 {
			return err
		}
		if owner == "" {
			ok, err = lock.RefreshFor(ctx, time.Minute+wait)
		}
		if wait > 0 {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(wait):
			}
		}
		if owner != "" {
			ok, err = lock.IsOwned(ctx)
		}
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("Telegram 接收锁已失效")
		}
		current, err := loadBot(ctx)
		if err != nil {
			return err
		}
		if current.Token != b.Token {
			return errors.New("机器人 Token 已更换，结束旧连接")
		}

		// 同一批里的群消息只写一次群组列表。
		changed := false
		for _, u := range updates {
			if u.ID >= offset && groups.observe(me.ID, u) {
				changed = true
			}
		}
		if changed {
			if err := cache.Put(ctx, key+":groups", groups, 24*time.Hour); err != nil {
				return err
			}
		}
		started := time.Now()
		for _, u := range updates {
			if ctx.Err() != nil {
				return nil
			}
			if u.ID < offset {
				continue
			}
			// 慢处理器占用过半租期后先续锁，剩余更新从 offset 继续获取。
			if time.Since(started) > 30*time.Second {
				break
			}
			// Telegram 客户端需要及时结束按钮的加载状态，过期回调不影响业务处理。
			if q := u.Callback; q != nil {
				if _, err := request(ctx, client, b.Token, "answerCallbackQuery", map[string]string{"callback_query_id": q.ID}, nil); err != nil {
					slog.WarnContext(ctx, "Telegram 按钮确认失败", "update_id", u.ID)
				}
			}
			if err := h.handle(ctx, me, u); err != nil {
				return updateError{u.ID, err}
			}
			offset = u.ID + 1
			// 收到退出信号后仍记下已完成的更新，接管节点从下一条继续。
			if err := cache.Put(context.WithoutCancel(ctx), key+":offset", offset, 24*time.Hour); err != nil {
				return err
			}
		}
	}
	return nil
}

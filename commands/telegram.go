package commands

import (
	"context"
	"errors"
	"slices"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/console"

	"github.com/dawnim/laravel-go-server/support/telegram"
)

const webhookExit = 78

type Telegram struct {
	Handlers telegram.Handlers
}

func (*Telegram) Name() string        { return "admin:telegram" }
func (*Telegram) Description() string { return "通过长轮询接收 Telegram 指令和按钮回调" }
func (*Telegram) LongRunning() bool   { return true }

func (cmd *Telegram) Run(ctx context.Context, c *console.Console) error {
	err := cmd.Handlers.Poll(ctx)
	if errors.Is(err, telegram.ErrWebhook) {
		return &console.ExitError{Code: webhookExit, Err: err}
	}
	return err
}

type telegramSupervisor struct {
	next     time.Time
	revision [32]byte
	lock     *cache.AtomicLock
	child    *child
}

func (m *manager) syncTelegram(ctx context.Context, now time.Time) bool {
	t := m.telegram
	t.next = now.Add(2 * time.Second)
	revision, err := telegram.PollingRevision(ctx)
	if err != nil {
		m.console.Warn("无法读取 Telegram 配置")
		return false
	}
	if t.child != nil && t.revision == revision {
		if ok, err := t.lock.Refresh(ctx); err == nil && ok {
			return false
		}
	}
	changed := t.child != nil
	if changed {
		if t.child.running != nil {
			_, _ = t.child.running.Stop(3 * time.Second)
		}
		_, _ = t.lock.Release(ctx)
		m.children = slices.DeleteFunc(m.children, func(c *child) bool { return c == t.child })
		t.child, t.lock = nil, nil
	}
	if revision == [32]byte{} {
		return changed
	}
	lock := cache.Lock(telegram.PollLock, 20*time.Second)
	ok, err := lock.Acquire(ctx)
	if err != nil {
		m.console.Warn("无法获取 Telegram 接收锁")
	}
	if !ok {
		return changed
	}
	t.revision, t.lock = revision, lock
	t.child = &child{Role: "telegram", args: []string{"admin:telegram"}}
	m.children = append(m.children, t.child)
	return true
}

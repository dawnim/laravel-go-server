package telegram

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
)

type Chat struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type ChatList struct {
	Username string `json:"username"`
	Chats    []Chat `json:"chats"`
	Webhook  bool   `json:"webhook"`
	Limited  bool   `json:"limited"`
}

type webhookInfo struct {
	URL     string `json:"url"`
	Pending int    `json:"pending_update_count"`
}

// DiscoverChats reads the receiver's groups or peeks at pending updates without acknowledging them.
func DiscoverChats(ctx context.Context, token string) (ChatList, error) {
	list := ChatList{Chats: []Chat{}}
	if !ValidToken(token) {
		return list, errors.New("请填写有效的机器人 Token")
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	client := laravel.ServicesOf[apiClient](ctx).Client
	var info webhookInfo
	if _, err := request(ctx, client, token, "getWebhookInfo", struct{}{}, &info); err != nil {
		return list, err
	}
	if info.URL != "" {
		list.Webhook = true
		return list, nil
	}
	var me botUser
	if _, err := request(ctx, client, token, "getMe", struct{}{}, &me); err != nil {
		return list, err
	}
	list.Username = me.Username
	id := strconv.FormatInt(me.ID, 10)
	key := keyPrefix + id
	groups, err := knownGroups(ctx, key)
	if err != nil {
		return list, err
	}
	if info.Pending > 0 {
		// 与接收进程共用一把锁，避免短轮询中断它正在等待的请求。
		lock := cache.Lock(PollLock, 15*time.Second)
		ok, err := lock.Acquire(ctx)
		if err != nil {
			return list, err
		}
		if ok {
			defer lock.Release(context.WithoutCancel(ctx))
		} else {
			// 设置页可以在原机器人运行时，预览另一台机器人的群组。
			b, err := loadBot(ctx)
			ok = err == nil && b.id != id
		}
		if ok {
			var updates []update
			if _, err := request(ctx, client, token, "getUpdates", map[string]int{"limit": 100}, &updates); err != nil {
				return list, err
			}
			list.Limited = info.Pending > len(updates)
			for _, u := range updates {
				groups.observe(me.ID, u)
			}
		}
	}
	list.Chats = slices.SortedFunc(maps.Values(groups), func(a, b Chat) int {
		return cmp.Or(cmp.Compare(a.Title, b.Title), cmp.Compare(a.ID, b.ID))
	})
	return list, nil
}

type groupList map[int64]Chat

func knownGroups(ctx context.Context, key string) (groupList, error) {
	groups, ok, err := cache.Get[groupList](ctx, key+":groups")
	if !ok {
		groups = groupList{}
	}
	return groups, err
}

func (groups groupList) observe(botID int64, u update) bool {
	var chat chatInfo
	if member := u.Member; member != nil {
		chat = member.Chat
		status := member.New.Status
		if status == "left" || status == "kicked" || status == "restricted" && (!member.New.IsMember || !member.New.CanSend) {
			delete(groups, chat.ID)
			return true
		}
	} else if message := cmp.Or(u.Message, u.Edited); message != nil {
		chat = message.Chat
		if message.Left.ID != 0 && message.Left.ID == botID {
			delete(groups, chat.ID)
			return true
		}
		if message.MigrateTo != 0 {
			delete(groups, chat.ID)
			chat.ID = message.MigrateTo
		}
		delete(groups, message.MigrateFrom)
	}
	if chat.Type != "group" && chat.Type != "supergroup" {
		return false
	}
	groups[chat.ID] = Chat{ID: strconv.FormatInt(chat.ID, 10), Title: chat.Title}
	return true
}

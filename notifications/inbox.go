package notifications

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.laravel.com/notification"

	"github.com/dawnim/laravel-go-server/models"
)

// Inbox targets an internal page. Its destination keeps the usual permissions.
type Inbox struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	Path  string `json:"path"`
}

func (n Inbox) Validate() error {
	if strings.TrimSpace(n.Title) == "" || utf8.RuneCountInString(n.Title) > 255 || len(n.Body) > 65535 {
		return errors.New("通知标题或内容不符合要求")
	}
	if n.Path != "" && (!strings.HasPrefix(n.Path, "/") || strings.HasPrefix(n.Path, "//") || strings.Contains(n.Path, "\\") || strings.ContainsFunc(n.Path, unicode.IsControl) || utf8.RuneCountInString(n.Path) > 255) {
		return errors.New("通知链接必须是站内地址")
	}
	return nil
}

func (n Inbox) Messages(context.Context, *models.AdminUser) (notification.Messages, error) {
	return notification.Messages{Channels: []any{n}}, nil
}

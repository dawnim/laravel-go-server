package maillogs

import (
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
)

func Index(r *web.Request) *web.Response {
	return handlers.ListLogs[models.AdminMailLog](r, false, "email", "subject", "mailer", "sender")
}

func Destroy(r *web.Request) *web.Response {
	return handlers.PruneLogs[models.AdminMailLog](r, "mail-logs")
}

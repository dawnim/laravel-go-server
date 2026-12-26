package loginlogs

import (
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
)

func Index(r *web.Request) *web.Response { return list(r, false) }
func Mine(r *web.Request) *web.Response  { return list(r, true) }
func list(r *web.Request, personal bool) *web.Response {
	return handlers.ListLogs[models.AdminLoginLog](r, personal, "username", "ip")
}

func Destroy(r *web.Request) *web.Response {
	return handlers.PruneLogs[models.AdminLoginLog](r, "login-logs")
}

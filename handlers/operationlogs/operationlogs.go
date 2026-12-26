package operationlogs

import (
	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
)

func Index(r *web.Request) *web.Response { return list(r, false) }
func Mine(r *web.Request) *web.Response  { return list(r, true) }
func list(r *web.Request, personal bool) *web.Response {
	return handlers.ListLogs[models.AdminOperationSummary](r, personal, "username", "resource", "ip", "action", "route")
}

func Show(r *web.Request) *web.Response {
	return handlers.Result(model.FromRoute[models.AdminOperationLog](r, "id"))
}

func ShowMine(r *web.Request) *web.Response {
	return handlers.Result(model.Query[models.AdminOperationLog]().WhereEq("user_id", models.CurrentUser(r).ID).FromRoute(r, "id"))
}

func Destroy(r *web.Request) *web.Response {
	return handlers.PruneLogs[models.AdminOperationLog](r, "operation-logs")
}

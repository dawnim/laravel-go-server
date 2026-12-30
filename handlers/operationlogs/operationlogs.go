package operationlogs

import (
	laravel "go.laravel.com"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func Index(r *web.Request) *web.Response { return list(r, false) }
func Mine(r *web.Request) *web.Response  { return list(r, true) }
func list(r *web.Request, personal bool) *web.Response {
	return handlers.ListLogs[models.AdminOperationSummary](r, personal, "username", "resource", "ip", "action", "route")
}

func Show(r *web.Request) *web.Response     { return show(r, false) }
func ShowMine(r *web.Request) *web.Response { return show(r, true) }

func show(r *web.Request, personal bool) *web.Response {
	me := models.CurrentUser(r)
	q := model.Query[models.AdminOperationLog]()
	if personal {
		q = q.WhereEq("user_id", me.ID)
	}
	entry, err := q.FromRoute(r, "id")
	if err != nil {
		return web.Fail(err)
	}
	resource := entry.Resource
	// Import snapshots use the sheet name and contain a batch of rows.
	if entry.Action == "import" {
		resource = "app." + resource
	}
	for _, menu := range laravel.ServicesOf[*services.Navigation](r).Business {
		if menu.Key != resource || len(menu.Fields) == 0 {
			continue
		}
		rows, batch := entry.After.V.([]any)
		if !batch {
			rows = []any{entry.Before.V, entry.After.V}
		}
		for _, field := range menu.Fields {
			if menu.AllowField(me, field.Name, "read") {
				continue
			}
			for _, row := range rows {
				values, _ := row.(map[string]any)
				delete(values, field.Name)
			}
		}
	}
	entry.IPLocation = handlers.LogLocations{}.Lookup(r, entry.IP)
	return handlers.OK(entry)
}

func Destroy(r *web.Request) *web.Response {
	return handlers.PruneLogs[models.AdminOperationLog](r, "operation-logs")
}

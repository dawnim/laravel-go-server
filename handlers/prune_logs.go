package handlers

import (
	"context"

	"go.laravel.com/date"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func PruneLogs[T models.AdminLoginLog | models.AdminOperationLog | models.AdminMailLog | models.AdminTaskLog](r *web.Request, resource string) *web.Response {
	input, err := r.Query[struct {
		Before int64 `json:"before"`
	}]()
	if err != nil {
		return web.Fail(err)
	}
	q := model.Query[T]()
	if resource == "task-logs" {
		q = q.WhereNotIn("status", []string{"waiting", "running"})
	}
	criteria := map[string]any{}
	if r.PathValue("id") != "" || r.URL.Query().Has("ids") {
		if r.URL.Query().Has("before") {
			return Error(422, "请选择一种清理方式")
		}
		ids, err := RecordIDs(r)
		if err != nil {
			return web.Fail(err)
		}
		q = q.WhereIn("id", ids)
		criteria["ids"] = ids
	} else if input.Before > 0 && input.Before <= date.Now(r).Unix() {
		q = q.WhereLt("created_at", input.Before)
		criteria["before"] = input.Before
	} else {
		return Error(422, "请选择不晚于当前时间的清理截止时间")
	}
	deleted, err := services.DeleteLogBatches(r, q.Select("id"), func(ctx context.Context, n int64) error {
		criteria["count"] = n
		return services.Audit(ctx, r, resource, "destroy", 0, criteria, map[string]any{"count": 0})
	})
	return Result(map[string]int64{"deleted": deleted}, err)
}

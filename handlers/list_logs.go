package handlers

import (
	"slices"
	"strings"

	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/models"
)

func ListLogs[T models.AdminLoginLog | models.AdminOperationSummary | models.AdminMailLog](r *web.Request, personal bool, search ...string) *web.Response {
	f, err := r.Query[struct {
		Filters
		Sender   string `json:"sender"`
		Route    string `json:"route"`
		From     int64  `json:"from"`
		Until    int64  `json:"until"`
		IP       string `json:"ip"`
		Resource string `json:"resource"`
		Email    string `json:"email"`
		Subject  string `json:"subject"`
	}]()
	if err != nil {
		return web.Fail(err)
	}
	q := model.Query[T]().WhereEqIf(personal, "user_id", models.CurrentUser(r).ID)
	for field, value := range map[string]string{"sender": f.Sender, "route": f.Route, "ip": f.IP, "resource": f.Resource, "email": f.Email, "subject": f.Subject} {
		if value = strings.TrimSpace(value); value != "" && slices.Contains(search, field) {
			q = q.Where(field, "like", "%"+value+"%")
		}
	}
	if f.From > 0 {
		q = q.WhereGe("created_at", f.From)
	}
	if f.Until > 0 {
		q = q.WhereLt("created_at", f.Until)
	}
	if f.SortOrder == "asc" {
		q = q.OrderBy("created_at").OrderBy("id")
	} else {
		q = q.OrderByDesc("created_at").OrderByDesc("id")
	}
	return Result(List(r, q, f.Filters, search...))
}

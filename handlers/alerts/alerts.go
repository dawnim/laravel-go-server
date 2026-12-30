package alerts

import (
	"context"
	"strings"
	"unicode/utf8"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func Index(r *web.Request) *web.Response {
	f, err := r.Query[struct {
		handlers.Filters
		Level string `json:"level"`
		From  int64  `json:"from"`
		Until int64  `json:"until"`
	}]()
	if err != nil {
		return web.Fail(err)
	}
	q := model.Query[models.AdminAlert]().WhereEqIf(f.Level != "", "level", f.Level).OrderByDesc("created_at").OrderByDesc("id")
	if f.From > 0 {
		q = q.WhereGe("created_at", f.From)
	}
	if f.Until > 0 {
		q = q.WhereLt("created_at", f.Until)
	}
	return handlers.Result(handlers.List(r, q, f.Filters, "summary", "subject"))
}

func Show(r *web.Request) *web.Response {
	item, err := model.FromRoute[models.AdminAlert](r, "id")
	if err != nil {
		return web.Fail(err)
	}
	actions, err := model.Query[models.AdminAlertAction]().WhereEq("alert_id", item.ID).OrderByDesc("id").Get(r)
	if err != nil {
		return web.Fail(err)
	}
	type evidence struct {
		ID         int64  `json:"id"`
		Username   string `json:"username"`
		IP         string `json:"ip"`
		IPLocation string `json:"ip_location"`
		Action     string `json:"action"`
		CreatedAt  int64  `json:"created_at"`
	}
	locations := handlers.LogLocations{}
	records := []evidence{}
	if strings.HasPrefix(item.Rule, "login_") {
		rows, err := model.Query[models.AdminLoginLog]().WhereIn("id", item.Evidence.V).OrderByDesc("id").Get(r)
		if err != nil {
			return web.Fail(err)
		}
		for _, v := range rows {
			records = append(records, evidence{v.ID, v.Username, v.IP, locations.Lookup(r, v.IP), v.Message, v.CreatedAt})
		}
	} else {
		rows, err := model.Query[models.AdminOperationSummary]().WhereIn("id", item.Evidence.V).OrderByDesc("id").Get(r)
		if err != nil {
			return web.Fail(err)
		}
		for _, v := range rows {
			records = append(records, evidence{v.ID, v.Username, v.IP, locations.Lookup(r, v.IP), v.Route + " · " + v.Action, v.CreatedAt})
		}
	}
	return handlers.OK(map[string]any{"alert": item, "actions": actions, "records": records})
}

func Resolve(r *web.Request) *web.Response {
	f, err := r.Bind[struct {
		Status int    `json:"status"`
		Remark string `json:"remark"`
	}]()
	if err != nil {
		return web.Fail(err)
	}
	f.Remark = strings.TrimSpace(f.Remark)
	if f.Status < 1 || f.Status > 3 || utf8.RuneCountInString(f.Remark) > 512 {
		return handlers.Error(422, "请检查处置状态和说明")
	}
	id, err := handlers.ID(r)
	if err != nil {
		return web.Fail(err)
	}
	actor := models.CurrentUser(r)
	err = db.Transaction(r, func(ctx context.Context) error {
		item, err := model.Query[models.AdminAlert]().LockForUpdate().Find(ctx, id)
		if err != nil {
			return err
		}
		if (item.Status == 1) == (f.Status == 1) {
			return web.Errorf(409, "告警状态已变更，请刷新后重试")
		}
		if _, err = db.Table("admin_alerts").WhereEq("id", id).Update(ctx, db.Values{"status": f.Status}); err != nil {
			return err
		}
		if err = model.Create(ctx, &models.AdminAlertAction{AlertID: id, UserID: actor.ID, Username: actor.Username, Status: f.Status, Remark: f.Remark, CreatedAt: date.Now(ctx).Unix()}); err != nil {
			return err
		}
		return services.Audit(ctx, r, "alerts", "resolve", id, db.Values{"status": item.Status}, f)
	})
	return handlers.Result(nil, err)
}

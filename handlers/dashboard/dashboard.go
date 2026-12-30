package dashboard

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

type Point struct {
	Date       string `json:"date"`
	Logins     int    `json:"logins"`
	Operations int    `json:"operations"`
}

func Show(r *web.Request) *web.Response {
	me := models.CurrentUser(r)
	now := date.Now(r)
	if name := r.URL.Query().Get("timezone"); name != "" {
		location, err := time.LoadLocation(name)
		if err != nil {
			return handlers.Error(422, "时区无效")
		}
		now = now.In(location)
	}
	start := date.StartOfDay(now).AddDate(0, 0, -9)
	trend := make([]Point, 10)
	for i := range trend {
		trend[i].Date = start.AddDate(0, 0, i).Format("01-02")
	}
	year := time.Date(now.Year(), 1, 1, 0, 0, 0, 0, now.Location())
	yearly := make([]Point, 12)
	for i := range yearly {
		yearly[i].Date = year.AddDate(0, i, 0).Format("01")
	}
	data := map[string]any{"trend": trend, "yearly": yearly}
	for _, table := range []string{"users", "roles", "departments", "attachments"} {
		if !me.Can("admin." + table + ".index") {
			data[table] = 0
			continue
		}
		q := db.Table("admin_" + table)
		if table == "attachments" {
			q = services.Owner{Type: "admin", ID: me.ID}.ManagedLibrary(r).Select("id")
		}
		if table == "users" {
			users, err := me.VisibleUsers(r, "admin.users.index")
			if err != nil {
				return web.Fail(err)
			}
			q = users.Select("id")
		}
		total, err := q.Count(r)
		if err != nil {
			return web.Fail(err)
		}
		data[table] = total
	}
	for _, metric := range []string{"login", "operation"} {
		var userID int64
		if !me.Can("admin." + metric + "-logs.index") {
			userID = me.ID
		}
		days, err := aggregate(r, metric, userID, start, trend, 0, 1)
		if err != nil {
			return web.Fail(err)
		}
		data[metric+"s"] = days
		if _, err := aggregate(r, metric, userID, year, yearly, 1, 0); err != nil {
			return web.Fail(err)
		}
	}
	recent, err := model.Query[models.AdminLoginLog]().WhereEqIf(!me.Can("admin.login-logs.index"), "user_id", me.ID).
		OrderByDesc("created_at").OrderByDesc("id").Limit(8).Get(r)
	locations := handlers.LogLocations{}
	for i := range recent {
		recent[i].IPLocation = locations.Lookup(r, recent[i].IP)
	}
	data["recent"] = recent
	return handlers.Result(data, err)
}

// Group in SQL. Boundaries are computed in the viewer's time zone, including DST.
func aggregate(ctx context.Context, metric string, userID int64, start time.Time, points []Point, months, days int) (int, error) {
	type count struct {
		Bucket int
		Total  int
	}
	load := func(ctx context.Context) ([]count, error) {
		var expr strings.Builder
		expr.WriteString("CASE")
		args := make([]any, len(points))
		for i := range points {
			args[i] = start.AddDate(0, months*(i+1), days*(i+1)).Unix()
			fmt.Fprintf(&expr, " WHEN created_at < ? THEN %d", i)
		}
		expr.WriteString(" END AS bucket, COUNT(*) AS total")

		return db.Table("admin_"+metric+"_logs").WhereEqIf(userID != 0, "user_id", userID).
			WhereGe("created_at", start.Unix()).WhereLt("created_at", args[len(args)-1]).
			SelectRaw(expr.String(), args...).GroupBy("bucket").Get[count](ctx)
	}
	var result []count
	var err error
	if months > 0 {
		key := fmt.Sprintf("%s%s:%d:%s:%d", services.TempDashboard, metric, userID, start.Location(), start.Year())
		result, err = cache.Remember(ctx, key, time.Minute, load)
	} else {
		result, err = load(ctx)
	}
	if err != nil {
		return 0, err
	}
	total := 0
	for _, row := range result {
		total += row.Total
		if metric == "login" {
			points[row.Bucket].Logins = row.Total
		} else {
			points[row.Bucket].Operations = row.Total
		}
	}
	return total, nil
}

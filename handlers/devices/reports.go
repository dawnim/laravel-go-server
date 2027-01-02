package devices

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"
	"golang.org/x/mod/semver"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

type day struct {
	Date      string `json:"date"`
	Activated int    `json:"activated"`
	Active    int    `json:"active"`
	retained  [31]int
}

// 先按激活日和活跃日交叉统计。站点的自然日边界由 Go 计算，不依赖数据库时区。
func activity(ctx context.Context, q *db.Query, today time.Time, days int) ([]day, error) {
	start := today.AddDate(0, 0, 1-days)
	trend := make([]day, days)
	indices := make(map[string]int, days)
	var expr strings.Builder
	expr.WriteString("CASE")
	bounds := make([]any, days)
	for i := range days {
		d := start.AddDate(0, 0, i)
		trend[i].Date = d.Format(time.DateOnly)
		indices[trend[i].Date] = i
		bounds[i] = d.Unix()
		fmt.Fprintf(&expr, " WHEN d.activated_at < ? THEN %d", i-1)
	}
	fmt.Fprintf(&expr, " ELSE %d END AS cohort, COUNT(*) AS total", days-1)
	rows, err := q.Join("admin_device_days as a", "a.device_id", "=", "d.id").
		WhereGe("a.active_date", trend[0].Date).WhereLe("a.active_date", trend[days-1].Date).
		Select("a.active_date").SelectRaw(expr.String(), bounds...).GroupBy("cohort", "a.active_date").
		Get[struct {
		ActiveDate    string
		Cohort, Total int
	}](ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		i := indices[row.ActiveDate]
		trend[i].Active += row.Total
		// 窗口以前激活的设备只计入活跃数。
		if row.Cohort < 0 {
			continue
		}
		delta := i - row.Cohort
		if delta == 0 {
			trend[i].Activated += row.Total
		}
		if delta > 0 && delta <= 30 {
			trend[row.Cohort].retained[delta] = row.Total
		}
	}
	return trend, nil
}

func (f filters) period() int { return min(max(cmp.Or(f.Days, 30), 1), 90) }

func Retention(r *web.Request) *web.Response {
	f, err := r.Query[filters]()
	if err != nil {
		return web.Fail(err)
	}
	today, days := date.StartOfDay(date.Now(r)), f.period()
	q := f.devices().WhereGe("d.activated_at", today.AddDate(0, 0, 1-days).Unix())
	trend, err := activity(r, q, today, days)
	if err != nil {
		return web.Fail(err)
	}
	rows := make([]map[string]any, 0, len(trend))
	for i := len(trend) - 1; i >= 0; i-- {
		d := trend[i]
		row := map[string]any{"date": d.Date, "total": d.Activated}
		for _, n := range []int{1, 3, 7, 30} {
			var count any
			if i+n < len(trend) {
				count = d.retained[n]
			}
			row[fmt.Sprintf("day%d", n)] = count
		}
		rows = append(rows, row)
	}
	return handlers.OK(map[string]any{"items": rows})
}

func Overview(r *web.Request) *web.Response {
	f, err := r.Query[filters]()
	if err != nil {
		return web.Fail(err)
	}
	q := f.devices()
	today := date.StartOfDay(date.Now(r))
	month := today.AddDate(0, 0, -29).Unix()
	totals, err := q.SelectRaw(`COUNT(*) AS total,
		COUNT(CASE WHEN activated_at >= ? THEN 1 END) AS activated,
		COUNT(CASE WHEN last_active_at >= ? THEN 1 END) AS active,
		COUNT(CASE WHEN last_active_at >= ? THEN 1 END) AS weekly,
		COUNT(CASE WHEN last_active_at >= ? THEN 1 END) AS monthly`,
		today.Unix(), today.Unix(), today.AddDate(0, 0, -6).Unix(), month).
		First[struct{ Total, Activated, Active, Weekly, Monthly int }](r)
	if err != nil {
		return web.Fail(err)
	}
	me := models.CurrentUser(r)
	full := me.CanAll("admin.devices.index")
	detail := full && me.CanAll("admin.devices.detail")
	data := map[string]any{
		"today": today.Format(time.DateOnly), "total": totals.Total, "activated": totals.Activated,
		"active": totals.Active, "weekly": totals.Weekly, "monthly": totals.Monthly,
		"access": map[string]bool{"detail": detail, "identifier": detail && me.CanAll("admin.devices.identifier"), "errors": full && me.CanAll("admin.devices.errors")},
	}
	if f.Summary {
		return handlers.OK(data)
	}
	days := f.period()
	data["trend"], err = activity(r, q, today, days)
	if err != nil {
		return web.Fail(err)
	}
	recent := q.WhereGe("last_active_at", today.AddDate(0, 0, 1-days).Unix())
	for key, column := range map[string]string{
		"platforms": "platform", "versions": "app_version", "resources": "resource_version",
		"models": "model", "regions": "last_region", "channels": "channel", "systems": "os_version",
	} {
		data[key], err = recent.WhereNe(column, "").Select(column+" as name", "count(*) as total").
			GroupBy(column).OrderByDesc("total").OrderBy(column).Limit(20).
			Get[struct {
			Name  string `json:"name"`
			Total int    `json:"total"`
		}](r)
		if err != nil {
			return web.Fail(err)
		}
	}
	data["coverage"], err = coverage(r, q.WhereGe("last_active_at", month))
	return handlers.Result(data, err)
}

type adoption struct {
	Platform string `json:"platform"`
	Version  string `json:"version"`
	Resource bool   `json:"resource"`
	Total    int    `json:"total"`
	Updated  int    `json:"updated"`
}

var releaseVersion = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

// 版本按语义比较，资源覆盖率只计算与清单原生版本相同的设备。
func coverage(ctx context.Context, q *db.Query) ([]adoption, error) {
	policy, err := services.ReadAppUpdate(ctx)
	if err != nil {
		return nil, err
	}
	var bundle struct{ Site, Native, Version string }
	if len(policy.Bundle) > 0 {
		if err := json.Unmarshal(policy.Bundle, &bundle); err != nil {
			return nil, err
		}
		if bundle.Site != strings.TrimRight(config.From(ctx).App.URL, "/") {
			bundle.Version = ""
		}
	}
	items := []adoption{}
	if !releaseVersion.MatchString(policy.AndroidLatest) && !releaseVersion.MatchString(policy.IOSLatest) && !releaseVersion.MatchString(bundle.Version) {
		return items, nil
	}
	rows, err := q.WhereIn("platform", []string{"android", "ios"}).
		Select("platform", "app_version", "resource_version", "count(*) as total").
		GroupBy("platform", "app_version", "resource_version").
		Get[struct {
		Platform, AppVersion, ResourceVersion string
		Total                                 int
	}](ctx)
	if err != nil {
		return nil, err
	}
	for _, platform := range []string{"android", "ios"} {
		app := adoption{Platform: platform, Version: policy.AndroidLatest}
		if platform == "ios" {
			app.Version = policy.IOSLatest
		}
		res := adoption{Platform: platform, Version: bundle.Version, Resource: true}
		for _, row := range rows {
			if row.Platform != platform {
				continue
			}
			app.Total += row.Total
			if semver.Compare("v"+row.AppVersion, "v"+app.Version) >= 0 {
				app.Updated += row.Total
			}
			if row.AppVersion == bundle.Native {
				res.Total += row.Total
				if semver.Compare("v"+row.ResourceVersion, "v"+res.Version) >= 0 {
					res.Updated += row.Total
				}
			}
		}
		for _, a := range []adoption{app, res} {
			if a.Total > 0 && releaseVersion.MatchString(a.Version) {
				items = append(items, a)
			}
		}
	}
	return items, nil
}

package devices

import (
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

type filters struct {
	handlers.Filters
	Platform   string `json:"platform"`
	Channel    string `json:"channel"`
	AppVersion string `json:"app_version"`
	UniqueID   string `json:"unique_id"`
	DeviceID   int64  `json:"device_id"`
	ErrorCode  string `json:"error_code"`
	Days       int    `json:"days"`
	Summary    bool   `json:"summary"`
}

func (f filters) devices() *db.Query {
	return db.Table("admin_devices as d").
		WhereEqIf(f.Platform != "", "d.platform", f.Platform).
		WhereEqIf(f.Channel != "", "d.channel", f.Channel)
}

func (f filters) search(r *web.Request) (*db.Query, error) {
	q := f.devices().WhereEqIf(f.DeviceID > 0, "d.id", f.DeviceID)
	if name := strings.TrimSpace(f.Keyword); name != "" {
		q = q.WhereGroup(func(b *db.Query) *db.Query {
			pattern := "%" + name + "%"
			return b.WhereLike("d.model", pattern, false).OrWhereLike("d.manufacturer", pattern, false)
		})
	}
	if number := strings.TrimSpace(f.UniqueID); number != "" {
		// 异常查看权限不包含反查账号关联的权限。
		if !models.CurrentUser(r).CanAll("admin.devices.detail") {
			return nil, web.Errorf(403, "无权查看设备关联账号")
		}
		resolve := laravel.ServicesOf[*services.DeviceUsers](r).Resolve
		if resolve == nil {
			return q.WhereEq("d.id", 0), nil
		}
		id, err := resolve(r, number)
		if err != nil && !db.IsNotFound(err) {
			return nil, err
		}
		q = q.WhereIn("d.id", db.Table("admin_device_users").Select("device_id").WhereEq("user_id", id))
	}
	return q, nil
}

type device struct {
	models.AdminDevice
	UserCount  int    `json:"user_count"`
	Identifier string `db:"-" json:"identifier"`
}

func (d *device) mask() {
	if key := d.DeviceKey; len(key) >= 12 {
		d.Identifier = key[:4] + "…" + key[len(key)-4:]
	}
}

func Index(r *web.Request) *web.Response {
	f, err := r.Query[filters]()
	if err != nil {
		return web.Fail(err)
	}
	q, err := f.search(r)
	if err != nil {
		return web.Fail(err)
	}
	page := f.Pagination()
	users := db.Table("admin_device_users").SelectRaw("COUNT(*)").WhereColumn("device_id", "=", "d.id")
	rows, err := q.Select("d.*").SelectSub(users, "user_count").WhereEqIf(f.AppVersion != "", "d.app_version", f.AppVersion).
		OrderByDesc("d.last_active_at").OrderByDesc("d.id").Paginate[device](r, page)
	if err != nil {
		return web.Fail(err)
	}
	items := rows.Items()
	for i := range items {
		items[i].mask()
	}
	return handlers.OK(handlers.Page[device]{Items: items, Total: rows.Total(), Page: page.Number, PerPage: page.Size}).WithHeader("Cache-Control", "no-store")
}

func Show(r *web.Request) *web.Response {
	id, err := handlers.ID(r)
	if err != nil {
		return web.Fail(err)
	}
	record, err := db.Table("admin_devices").WhereEq("id", id).First[models.AdminDevice](r)
	if err != nil {
		return web.Fail(err)
	}
	type account struct {
		models.AdminDeviceUser
		services.DeviceAccount `db:"-"`
	}
	users, err := db.Table("admin_device_users").WhereEq("device_id", id).
		OrderByDesc("last_login_at").OrderByDesc("id").Get[account](r)
	if err != nil {
		return web.Fail(err)
	}
	d := device{AdminDevice: record, UserCount: len(users)}
	d.mask()
	if lookup := laravel.ServicesOf[*services.DeviceUsers](r).Lookup; lookup != nil && len(users) > 0 {
		ids := make([]int64, len(users))
		for i, u := range users {
			ids[i] = u.UserID
		}
		accounts, err := lookup(r, id, ids)
		if err != nil {
			return web.Fail(err)
		}
		for i, u := range users {
			users[i].DeviceAccount = accounts[u.UserID]
		}
	}
	now := date.Now(r)
	days, err := db.Table("admin_device_days").WhereEq("device_id", id).
		WhereGe("active_date", now.AddDate(0, 0, -29).Format(time.DateOnly)).
		OrderBy("active_date").Pluck[string](r, "active_date")
	if err != nil {
		return web.Fail(err)
	}
	return handlers.OK(map[string]any{"device": d, "users": users, "today": now.Format(time.DateOnly), "days": days}).WithHeader("Cache-Control", "no-store")
}

func Identifier(r *web.Request) *web.Response {
	id, err := handlers.ID(r)
	if err != nil {
		return web.Fail(err)
	}
	key, err := db.Table("admin_devices").WhereEq("id", id).Value[string](r, "device_key")
	return handlers.Result(map[string]string{"device_key": key}, err).WithHeader("Cache-Control", "no-store")
}

func Errors(r *web.Request) *web.Response {
	f, err := r.Query[filters]()
	if err != nil {
		return web.Fail(err)
	}
	q, err := f.search(r)
	if err != nil {
		return web.Fail(err)
	}
	type issue struct {
		models.AdminClientError
		Platform     string `json:"platform"`
		Manufacturer string `json:"manufacturer"`
		Model        string `json:"model"`
		OSVersion    string `db:"os_version" json:"os_version"`
	}
	page := f.Pagination()
	rows, err := q.Join("admin_client_errors as e", "e.device_id", "=", "d.id").
		WhereEqIf(f.AppVersion != "", "e.app_version", f.AppVersion).WhereEqIf(f.ErrorCode != "", "e.error_code", f.ErrorCode).
		Select("e.*", "d.platform", "d.manufacturer", "d.model", "d.os_version").
		OrderByDesc("e.last_at").OrderByDesc("e.id").Paginate[issue](r, page)
	if err != nil {
		return web.Fail(err)
	}
	return handlers.OK(handlers.Page[issue]{Items: rows.Items(), Total: rows.Total(), Page: page.Number, PerPage: page.Size}).WithHeader("Cache-Control", "no-store")
}

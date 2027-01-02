// Package deviceactivity records one activation per client and one visit per calendar day.
package deviceactivity

import (
	"cmp"
	"context"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/services"
	"github.com/dawnim/laravel-go-server/support/clientip"
	"github.com/dawnim/laravel-go-server/support/geoip"
)

type Activity struct {
	DeviceKey       string `json:"device_key"`
	Platform        string `json:"platform"`
	Manufacturer    string `json:"manufacturer"`
	Model           string `json:"model"`
	OSVersion       string `json:"os_version"`
	AppVersion      string `json:"app_version"`
	ResourceVersion string `json:"resource_version"`
	Channel         string `json:"channel"`
	Language        string `json:"language"`
	Timezone        string `json:"timezone"`
	ErrorCode       string `json:"error_code"`
	ErrorVersion    string `json:"error_version"`
}

func (f *Activity) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.DeviceKey, rule.Required, rule.UUIDVersion(4), rule.Lowercase),
		rule.Field(&f.Platform, rule.Required, rule.In("android", "ios", "web", "pwa", "weapp")),
		rule.Field(&f.Manufacturer, rule.Max(64)),
		rule.Field(&f.Model, rule.Max(128)),
		rule.Field(&f.OSVersion, rule.Max(64)),
		rule.Field(&f.AppVersion, rule.Max(32)),
		rule.Field(&f.ResourceVersion, rule.Max(32)),
		rule.Field(&f.Channel, rule.Max(32)),
		rule.Field(&f.Language, rule.Max(32)),
		rule.Field(&f.Timezone, rule.Max(64)),
		rule.Field(&f.ErrorVersion, rule.Max(32)),
		rule.Field(&f.ErrorCode, rule.In("location_timeout", "location_unavailable", "place_lookup",
			"update_download", "update_verify", "update_rollback", "native_plugin", "js_error", "unhandled_rejection")),
	)
}

func Store(r *web.Request) *web.Response {
	f, err := r.Validate[Activity]()
	if err != nil {
		return web.Fail(err)
	}
	location, _ := geoip.Lookup(r, clientip.IP(r))
	users := laravel.ServicesOf[*services.DeviceUsers](r)
	now := date.Now(r)
	ts, day := now.Unix(), now.Format(time.DateOnly)
	err = db.Transaction(r, func(ctx context.Context) error {
		// 首次时间、版本、地区和分发渠道仅在创建时写入。
		_, err := db.Table("admin_devices").Upsert(ctx, []db.Values{{
			"platform": f.Platform, "device_key": f.DeviceKey, "manufacturer": f.Manufacturer, "model": f.Model,
			"os_version": f.OSVersion, "app_version": f.AppVersion, "resource_version": f.ResourceVersion,
			"language": f.Language, "timezone": f.Timezone, "channel": f.Channel, "first_version": f.AppVersion,
			"first_region": location.Location, "last_region": location.Location, "activated_at": ts, "last_active_at": ts,
		}}, []string{"platform", "device_key"}, []string{"manufacturer", "model", "os_version", "app_version", "resource_version", "language", "timezone", "last_region", "last_active_at"})
		if err != nil {
			return err
		}
		id, err := db.Table("admin_devices").WhereEq("platform", f.Platform).WhereEq("device_key", f.DeviceKey).Value[int64](ctx, "id")
		if err != nil {
			return err
		}
		if _, err = db.Table("admin_device_days").InsertOrIgnore(ctx, db.Values{"active_date": day, "device_id": id}); err != nil {
			return err
		}
		if users.Bind != nil {
			userID, err := users.Bind(ctx, id, f.Platform)
			if err != nil {
				return err
			}
			if userID != 0 {
				_, err = db.Table("admin_device_users").UpsertSet(ctx, []db.Values{{
					"device_id": id, "user_id": userID, "first_login_at": ts, "last_login_at": ts, "login_count": 1,
				}}, []string{"device_id", "user_id"}, db.Values{"login_count": db.Raw("admin_device_users.login_count + 1"), "last_login_at": ts})
				if err != nil {
					return err
				}
			}
		}
		if f.ErrorCode != "" {
			_, err = db.Table("admin_client_errors").UpsertSet(ctx, []db.Values{{
				"device_id": id, "active_date": day, "app_version": f.AppVersion, "resource_version": cmp.Or(f.ErrorVersion, f.ResourceVersion),
				"error_code": f.ErrorCode, "occurrences": 1, "last_at": ts,
			}}, []string{"device_id", "active_date", "app_version", "resource_version", "error_code"},
				db.Values{"occurrences": db.Raw("admin_client_errors.occurrences + 1"), "last_at": ts})
		}
		return err
	})
	if err != nil {
		return web.Fail(err)
	}
	tomorrow := date.StartOfDay(now).AddDate(0, 0, 1)
	return web.JSON(map[string]int64{"day_remaining": tomorrow.Unix() - ts})
}

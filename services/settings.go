package services

import (
	"context"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/db"
)

type Defaults struct{ Captcha bool }

type SiteFooter struct {
	Copyright        string `json:"copyright"`
	ICP              string `json:"icp"`
	Police           string `json:"police"`
	SourceURL        string `json:"source_url"`
	DocsURL          string `json:"docs_url"`
	HideProjectLinks bool   `json:"hide_project_links"`
}

type SiteSettings struct {
	SiteFooter
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	Logo     string `json:"logo"`
	Captcha  bool   `json:"captcha"`
}

func Settings(ctx context.Context) (SiteSettings, error) {
	return cache.Remember(ctx, TempSettings, 5*time.Minute, ReadSettings)
}

func ReadSettings(ctx context.Context) (SiteSettings, error) {
	row, err := db.Table("admin_settings").WhereEq("key", "site").Value[db.JSON[SiteSettings]](ctx, "val")
	if db.IsNotFound(err) {
		return SiteSettings{Title: "青屿Admin", Subtitle: "管理后台", Captcha: laravel.ServicesOf[*Defaults](ctx).Captcha}, nil
	}
	return row.V, err
}

func SaveGroup[T any](ctx context.Context, key string, value db.JSON[T]) error {
	now := date.Now(ctx).Unix()
	_, err := db.Table("admin_settings").Upsert(ctx, []db.Values{{"key": key, "val": value, "created_at": now, "updated_at": now}}, []string{"key"}, []string{"val", "updated_at"})
	return err
}

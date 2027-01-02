package services

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"os"

	"go.laravel.com/config"
	"go.laravel.com/db"
)

type AppUpdate struct {
	Enabled       bool           `json:"enabled"`
	AndroidLatest string         `json:"android_latest"`
	AndroidMin    string         `json:"android_min"`
	IOSLatest     string         `json:"ios_latest"`
	IOSMin        string         `json:"ios_min"`
	AndroidURL    string         `json:"android_url"`
	IOSURL        string         `json:"ios_url"`
	Bundle        jsontext.Value `json:"bundle,omitempty"`
}

// ReadAppUpdate 为客户端和设备版本统计读取同一份更新策略。
func ReadAppUpdate(ctx context.Context) (AppUpdate, error) {
	row, err := db.Table("admin_settings").WhereEq("key", "app_update").Value[db.JSON[AppUpdate]](ctx, "val")
	if db.IsNotFound(err) {
		row.V.Enabled = true
	} else if err != nil {
		return AppUpdate{}, err
	}
	if row.V.Enabled {
		row.V.Bundle, err = os.ReadFile(config.From(ctx).App.PublicPath("updates", "manifest.json"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return AppUpdate{}, err
		}
	}
	return row.V, nil
}

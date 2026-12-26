package models

import "go.laravel.com/db"

type AdminSetting struct {
	ID  int64                   `json:"id"`
	Key string                  `json:"key"`
	Val db.JSON[map[string]any] `json:"-"`
	Timestamps
}

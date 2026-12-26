package models

import (
	"context"

	"go.laravel.com/date"
	"go.laravel.com/db"
)

type Timestamps struct {
	CreatedAt int64 `json:"created_at"`
	UpdatedAt int64 `json:"updated_at"`
}

func (t *Timestamps) Creating(ctx context.Context) error {
	t.CreatedAt = date.Now(ctx).Unix()
	t.UpdatedAt = t.CreatedAt
	return nil
}

func (t *Timestamps) Updating(ctx context.Context, values db.Values) error {
	t.UpdatedAt = date.Now(ctx).Unix()
	values["updated_at"] = t.UpdatedAt
	return nil
}

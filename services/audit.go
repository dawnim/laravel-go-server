package services

import (
	"bytes"
	"context"
	"encoding/json"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/support/clientip"
)

func Audit(ctx context.Context, r *web.Request, resource, action string, id int64, before, after any) error {
	user := models.CurrentUser(r)
	if task, ok := before.(models.AdminTask); ok {
		before = TaskSummary(task)
	}
	if task, ok := after.(models.AdminTask); ok {
		after = TaskSummary(task)
	}
	if before != nil && after != nil {
		a, err := snapshot(before)
		if err != nil {
			return err
		}
		b, err := snapshot(after)
		if err != nil {
			return err
		}
		for k, v := range a {
			if bytes.Equal(v, b[k]) || k == "updated_at" {
				delete(a, k)
				delete(b, k)
			}
		}
		before, after = a, b
	}
	return model.Create(ctx, &models.AdminOperationLog{
		AdminOperationSummary: models.AdminOperationSummary{
			UserID: user.ID, Username: user.Username, IP: clientip.IP(r), Route: r.Route().URI,
			Resource: resource, Action: action, ResourceID: id, Message: action + " " + resource,
			Status: 1, CreatedAt: date.Now(ctx).Unix(),
		},
		UserAgent: r.UserAgent(), Before: db.NewJSON(before), After: db.NewJSON(after),
	})
}

func snapshot(input any) (map[string]json.RawMessage, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	var out map[string]json.RawMessage
	err = json.Unmarshal(raw, &out)
	return out, err
}

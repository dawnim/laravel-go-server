package services

import (
	"testing"

	"github.com/dawnim/laravel-go-server/models"
)

func TestMenuTreeShowsActionsOnlyInManagement(t *testing.T) {
	items := []models.AdminMenu{
		{Key: "admin.positions", Type: "page", Source: "system", Status: 1, Transfers: true},
		{Key: "custom.publish", Type: "button", Source: "custom", Status: 1, ID: 42, ParentKey: "admin.positions"},
	}
	user := &models.AdminUser{Permissions: []string{"admin.positions.index"}}
	nav := MenuTree(items, user, false)
	if len(nav) != 1 || len(nav[0].Children) != 0 {
		t.Fatalf("navigation exposed actions: %+v", nav)
	}
	rows := MenuTree(items, user, true)[0].Children
	actions := Permissions(items)[0].Children
	if len(rows) != len(actions)+1 || rows[0].ID != 42 {
		t.Fatalf("missing custom or registered actions: %+v", rows)
	}
	for i, action := range actions {
		row := rows[i+1]
		if row.ID != 0 || row.Key != action.Key || row.Title != action.Title || row.Type != "button" || row.ParentKey != items[0].Key || row.Status != 1 {
			t.Errorf("wrong action: %+v", row)
		}
	}
}

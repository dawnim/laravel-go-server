package operationlogs_test

import (
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	admin "github.com/dawnim/laravel-go-server"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func TestLogFieldsFollowCurrentGrants(t *testing.T) {
	fields := []models.FieldPermission{{Name: "email", Read: true}}
	app := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{&admin.Admin{Menus: []models.AdminMenu{{Key: "bbs.users", Fields: fields}, {Key: "app.contacts", Fields: fields}}}},
		Drivers:  []db.Driver{sqlite.Driver},
	}, laraveltest.Env(map[string]string{
		"APP_ENV": "testing", "DATABASE_URL": "sqlite::memory:", "CACHE_STORE": "memory", "SESSION_DRIVER": "memory", "QUEUE_CONNECTION": "sync",
	}), laraveltest.RefreshDatabase)
	ctx := app.Context()
	role := models.AdminRole{Code: "audit", Name: "audit", Status: 1, Scope: "self", Permissions: db.NewJSON([]string{"admin.operation-logs.index", "bbs.users.email.read", "app.contacts.email.read"})}
	if err := model.Create(ctx, &role); err != nil {
		t.Fatal(err)
	}
	user := models.AdminUser{Username: "auditor", Name: "auditor", Status: 1, RoleIDs: db.NewJSON([]int64{role.ID}), PositionIDs: db.NewJSON([]int64{})}
	if err := model.Create(ctx, &user); err != nil {
		t.Fatal(err)
	}
	token, err := services.StartSession(ctx, user.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	client := app.WithToken(token)
	before := db.Values{"email": "old@example.com", "name": "old"}
	after := db.Values{"email": "new@example.com", "name": "new"}
	if err := model.InsertMany(ctx, []models.AdminOperationLog{
		{AdminOperationSummary: models.AdminOperationSummary{UserID: user.ID, Resource: "bbs.users", Action: "update"}, Before: db.NewJSON[any](before), After: db.NewJSON[any](after)},
		{AdminOperationSummary: models.AdminOperationSummary{UserID: user.ID, Resource: "app.contacts", Action: "destroy"}, Before: db.NewJSON[any](before)},
		{AdminOperationSummary: models.AdminOperationSummary{UserID: user.ID + 1, Resource: "contacts", Action: "import"}, After: db.NewJSON[any]([]any{before, after})},
	}); err != nil {
		t.Fatal(err)
	}
	client.GetJSON("/admin/me").AssertOK().AssertJSONPath("data.field_access", map[string]any{"app.contacts.email": []any{"read"}, "bbs.users.email": []any{}})
	const logs = "/admin/operation-logs/"
	const mine = "/admin/me/operation-logs/"
	client.GetJSON(logs+"1").AssertOK().AssertDontSee("example.com").AssertJSONPath("data.before.name", "old")
	client.GetJSON(mine+"1").AssertOK().AssertDontSee("example.com").AssertJSONPath("data.after.name", "new")
	client.GetJSON(mine+"2").AssertOK().AssertJSONPath("data.before.email", "old@example.com")
	client.GetJSON(mine + "3").AssertStatus(404)
	client.GetJSON(logs+"3").AssertOK().AssertJSONPath("data.after.1.email", "new@example.com")
	if err := model.Update(ctx, &role, db.Values{"scope": "all", "permissions": db.NewJSON([]string{"admin.operation-logs.index", "bbs.users.email.read"})}); err != nil {
		t.Fatal(err)
	}
	client.GetJSON(logs+"1").AssertOK().AssertJSONPath("data.before.email", "old@example.com").AssertJSONPath("data.after.email", "new@example.com")
	client.GetJSON(mine + "2").AssertOK().AssertDontSee("example.com")
	client.GetJSON(logs+"3").AssertOK().AssertDontSee("example.com").AssertJSONPath("data.after.1.name", "new")
}

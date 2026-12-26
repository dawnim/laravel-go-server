package attachments_test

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

func TestRemoteImageRequiresAttachmentManagement(t *testing.T) {
	c := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{admin.New()}, Drivers: []db.Driver{sqlite.Driver}},
		laraveltest.Env(map[string]string{"APP_ENV": "testing", "DATABASE_URL": "sqlite::memory:", "CACHE_STORE": "memory", "FILESYSTEM_DISK": "local", "SESSION_DRIVER": "memory"}), laraveltest.RefreshDatabase, laraveltest.FakeDisk("local"))
	const path = "/admin/attachments/remote"
	body := map[string]string{"url": "http://127.0.0.1/file.png"}
	c.PostJSON(path, body).AssertStatus(401)
	u := models.AdminUser{Username: "reader", Name: "Reader", Status: 1, RoleIDs: db.NewJSON([]int64{}), PositionIDs: db.NewJSON([]int64{})}
	if err := model.Create(c.Context(), &u); err != nil {
		t.Fatal(err)
	}
	token, err := services.StartSession(c.Context(), u.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	client := c.WithToken(token)
	client.PostJSON(path, body).AssertStatus(403)
	u.SuperAdmin = true
	if err := model.Save(c.Context(), &u); err != nil {
		t.Fatal(err)
	}
	client.PostJSON(path, body).AssertStatus(422)
}

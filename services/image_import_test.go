package services_test

import (
	"fmt"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func TestAdminImageImport(t *testing.T) {
	c := inboxApp(t)
	ctx := c.Context()
	manager, adminID := signedIn(t, c, "Manager")
	reader, _ := signedIn(t, c, "Reader")
	if _, err := model.Query[models.AdminUser]().WhereEq("id", adminID).Update(ctx, db.Values{"super_admin": true}); err != nil {
		t.Fatal(err)
	}
	file := upload(manager, "image.png", []byte("\x89PNG\r\n\x1a\nshared-image"))
	share := fmt.Sprintf("/admin/attachments/%d/share", file.ID)
	link := manager.PostJSON(share, nil).AssertOK().JSON[struct {
		Data models.AdminAttachment `json:"data"`
	}]().Data.URL
	const remote = "/admin/attachments/remote"
	reader.PostJSON(remote, payload{"url": link, "scope": "library"}).AssertStatus(403)
	reader.PostJSON("/admin/attachments/resolve", payload{"path": link, "scope": "library"}).AssertStatus(403)
	src := reader.PostJSON(remote, payload{"url": "http://localhost" + link, "scope": "personal"}).AssertOK().JSON[struct {
		Data models.AdminAttachment `json:"data"`
	}]().Data
	reader.PostJSON("/admin/attachments/resolve", payload{"path": link, "scope": "personal"}).AssertOK().AssertJSONPath("data.id", src.ID)
	reader.Get(src.URL).AssertOK().AssertSee("shared-image")
	manager.Get(src.URL).AssertStatus(404)
	manager.PostJSON(remote, payload{"url": link, "scope": "library"}).AssertOK().AssertJSONPath("data.id", file.ID)
	reader.PostJSON("/admin/messages", services.SendMessageInput{ReceiverID: adminID, AttachmentID: src.ID, RequestID: "image"}).AssertOK()
}

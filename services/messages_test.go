package services_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"go.laravel.com/auth"
	"go.laravel.com/broadcasttest"
	"go.laravel.com/db"

	"github.com/dawnim/laravel-go-server/events"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func TestMessagePrivacyReadAndIdempotency(t *testing.T) {
	c := inboxApp(t)
	a, alice := signedIn(t, c, "Alice")
	b, bob := signedIn(t, c, "Bob")
	other, manager := signedIn(t, c, "Another")
	grantAttachments(t, c, manager)
	sent := broadcasttest.New(c)
	file := personalUpload(a, "meeting.txt", []byte("meeting notes"))
	in := services.SendMessageInput{RequestID: "m-1", ReceiverID: bob, Body: "hello 👋", AttachmentID: file.ID}
	other.GetJSON("/admin/attachments").AssertOK().AssertJSONPath("data.total", 0)
	other.Get(file.URL).AssertStatus(404)
	other.PostJSON("/admin/messages", in).AssertStatus(404)
	bad := in
	bad.ReceiverID = 999
	a.PostJSON("/admin/messages", bad).AssertStatus(404)
	rollback := errors.New("cancel message")
	err := db.Transaction(auth.WithUser(c.Context(), &models.AdminUser{ID: alice}), func(ctx context.Context) error {
		if _, err := services.SendMessage(ctx, alice, in); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	c.AssertDatabaseCount("admin_messages", 0).AssertDatabaseCount("admin_attachments", 1)
	other.GetJSON("/admin/attachments").AssertOK().AssertJSONPath("data.total", 0)
	res := a.PostJSON("/admin/messages", in).AssertOK()
	msg := res.JSON[struct {
		Data models.AdminMessage `json:"data"`
	}]().Data
	if msg.Attachment == nil || msg.AttachmentID == file.ID {
		t.Fatal("message must retain a separate attachment")
	}
	a.PostJSON("/admin/messages", in).AssertOK().AssertJSONPath("data.id", msg.ID)
	other.PostJSON("/admin/messages", in).AssertStatus(404)
	c.AssertDatabaseCount("admin_messages", 1)
	c.AssertDatabaseHas("admin_attachments", db.Values{"id": msg.AttachmentID, "resource_table": "admin_messages", "resource_id": msg.ID})
	sent.AssertBroadcastedTimes[events.InboxChanged](1)
	sent.AssertBroadcasted(func(e events.InboxChanged, b broadcasttest.Broadcast) bool {
		return e.Name == "message.created" && len(b.Channels) == 2 && b.Payload()["body"] == nil
	})
	a.GetJSON("/admin/attachments").AssertStatus(403)
	shared := other.GetJSON("/admin/attachments").AssertOK().AssertJSONPath("data.total", 1).JSON[struct {
		Data struct {
			Items []models.AdminAttachment `json:"items"`
		} `json:"data"`
	}]().Data.Items[0]
	if shared.UserID != alice || shared.Name != file.Name || shared.FileID != file.FileID || shared.CategoryID == 0 || shared.ID == msg.AttachmentID || shared.ID == file.ID {
		t.Fatal("wrong library reference", shared)
	}
	other.Get(shared.URL).AssertOK().AssertSee("meeting notes")
	b.Get(shared.URL).AssertStatus(404)
	other.Get(msg.Attachment.URL).AssertStatus(404)
	if _, err := db.Table("admin_users").WhereEq("id", manager).Update(c.Context(), db.Values{"super_admin": true}); err != nil {
		t.Fatal(err)
	}
	other.GetJSON(fmt.Sprintf("/admin/files/%d", file.FileID)).AssertOK().AssertJSONPath("data.attachments.0.scope", "message").AssertJSONMissingPath("data.attachments.0.user_id").AssertJSONPath("data.attachments.0.name", "")
	other.DeleteJSON(fmt.Sprintf("/admin/attachments/%d", shared.ID)).AssertOK()
	other.Get(shared.URL).AssertStatus(404)
	a.Get(msg.Attachment.URL).AssertOK().AssertSee("meeting notes")
	b.Get(msg.Attachment.URL).AssertOK().AssertSee("meeting notes")
	b.GetJSON("/admin/unread").AssertOK().AssertJSONPath("data.messages", 1)
	b.GetJSON("/admin/conversations").AssertOK().AssertJSONPath("data.items.0.peer_id", alice).AssertJSONPath("data.items.0.unread", 1).AssertJSONPath("data.items.0.last_message.id", msg.ID)
	history := fmt.Sprintf("/admin/messages?peer_id=%d", alice)
	b.GetJSON(history).AssertOK().AssertJSONPath("data.items.0.body", "hello 👋")
	other.GetJSON(history).AssertOK().AssertJSONPath("data.items", []any{})
	in.AttachmentID = 0
	in.RequestID = "m-2"
	a.PostJSON("/admin/messages", in).AssertOK()
	b.PatchJSON(fmt.Sprintf("/admin/conversations/%d/read", alice), payload{"through_id": msg.ID}).AssertOK()
	b.GetJSON("/admin/unread").AssertOK().AssertJSONPath("data.messages", 1)
	b.GetJSON(fmt.Sprintf("%s&after_id=%d", history, msg.ID)).AssertOK().AssertJSONPath("data.items.0.request_id", "m-2")
}

func TestMessageAttachmentSharesExistingFileWithoutRenaming(t *testing.T) {
	c := inboxApp(t)
	a, alice := signedIn(t, c, "Alice")
	b, bob := signedIn(t, c, "Bob")
	manager, id := signedIn(t, c, "Manager")
	grantAttachments(t, c, id)
	body := []byte("shared note")
	original := upload(manager, "original.txt", body)
	first := personalUpload(a, "first.txt", body)
	second := personalUpload(b, "other.txt", body)
	a.PostJSON("/admin/messages", services.SendMessageInput{RequestID: "a", ReceiverID: bob, AttachmentID: first.ID}).AssertOK()
	b.PostJSON("/admin/messages", services.SendMessageInput{RequestID: "b", ReceiverID: alice, AttachmentID: second.ID}).AssertOK()
	manager.PostJSON("/admin/messages", services.SendMessageInput{RequestID: "c", ReceiverID: alice, AttachmentID: original.ID}).AssertOK()
	manager.GetJSON("/admin/attachments").AssertOK().AssertJSONPath("data.total", 1).AssertJSONPath("data.items.0.name", original.Name).AssertJSONPath("data.items.0.id", original.ID)
	c.AssertDatabaseCount("admin_files", 1).AssertDatabaseCount("admin_messages", 3)
}

func TestInboxNotificationRollbackAndRead(t *testing.T) {
	c := inboxApp(t)
	a, alice := signedIn(t, c, "Alice")
	b, _ := signedIn(t, c, "Bob")
	sent := broadcasttest.New(c)
	errCancel := errors.New("undo")
	err := db.Transaction(c.Context(), func(ctx context.Context) error {
		if err := services.Notify(ctx, alice, "未提交", "不可见", "/reports"); err != nil {
			return err
		}
		return errCancel
	})
	if !errors.Is(err, errCancel) {
		t.Fatal(err)
	}
	c.AssertDatabaseCount("admin_notifications", 0)
	sent.AssertNothingBroadcasted()
	if err := services.Notify(c.Context(), alice, "unsafe", "body", "//example.com"); err == nil {
		t.Fatal("unsafe link accepted")
	}
	if err := services.Notify(c.Context(), alice, "导出完成", "请及时下载", "/reports"); err != nil {
		t.Fatal(err)
	}
	sent.AssertBroadcastedTimes[events.InboxChanged](1)
	a.GetJSON("/admin/unread").AssertOK().AssertJSONPath("data.notifications", 1)
	data := a.GetJSON("/admin/notifications").AssertOK().AssertJSONPath("data.items.0.title", "导出完成").JSON[struct {
		Data struct {
			Items []models.AdminNotification `json:"items"`
		} `json:"data"`
	}]()
	path := fmt.Sprintf("/admin/notifications/%d/read", data.Data.Items[0].ID)
	b.GetJSON("/admin/notifications").AssertOK().AssertJSONPath("data.total", 0)
	b.PatchJSON(path, payload{}).AssertStatus(404)
	a.PatchJSON(path, payload{}).AssertOK()
	a.GetJSON("/admin/unread").AssertOK().AssertJSONPath("data.notifications", 0)
	if err := services.Notify(c.Context(), alice, "任务失败", "详情", ""); err != nil {
		t.Fatal(err)
	}
	a.PatchJSON("/admin/notifications/read", payload{}).AssertOK()
	a.GetJSON("/admin/unread").AssertOK().AssertJSONPath("data.notifications", 0)
}

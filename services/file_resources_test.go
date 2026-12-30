package services_test

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"testing"
	"time"

	"go.laravel.com/db"

	"github.com/dawnim/laravel-go-server/services"
)

func TestRetainedFileReuseAndDeletion(t *testing.T) {
	c := inboxApp(t)
	a, id := signedIn(t, c, "owner")
	const base = "/admin/files"
	a.GetJSON(base).AssertStatus(403)
	a.PostJSON(base+"/scan", payload{}).AssertStatus(403)
	if _, err := db.Table("admin_users").WhereEq("id", id).Update(c.Context(), db.Values{"super_admin": true}); err != nil {
		t.Fatal(err)
	}
	a.GetJSON(base).AssertOK().AssertJSONPath("data.stats.count", 0)
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 800, 650))); err != nil {
		t.Fatal(err)
	}
	pic := upload(a, "beach.png", buf.Bytes())
	stored := assertLocalFile(t, c, pic.SHA256, ".png")
	c.Disk("local").AssertExists(stored + ".thumb.jpg")
	detail := fmt.Sprintf("%s/%d", base, pic.FileID)
	remove := fmt.Sprintf("%s?ids=%d", base, pic.FileID)
	keep := payload{"ids": []int64{pic.FileID}, "retained": true}
	a.PostJSON(fmt.Sprintf("/admin/attachments/%d/share", pic.ID), payload{}).AssertOK()
	a.GetJSON("/admin/attachments?all=true&summary=true").AssertOK().AssertJSONPath("data.items.0.shared", true).AssertJSONPath("data.total", 1)
	a.GetJSON(detail).AssertOK().AssertJSONPath("data.library_count", 1).AssertJSONPath("data.share_count", 1).AssertJSONPath("data.attachments.0.shared", true)
	a.Get(detail + "/preview?thumb=1").AssertOK()
	a.DeleteJSON(remove).AssertOK().AssertJSONPath("data.skipped", 1)
	a.DeleteJSON(fmt.Sprintf("/admin/attachments/%d", pic.ID)).AssertOK()
	c.Travel(25 * time.Hour)
	a.PostJSON(base+"/scan", payload{}).AssertOK().AssertJSONPath("data.pending", 1)
	c.AssertDatabaseHas("admin_task_logs", db.Values{"name": "admin:files-scan", "status": "success"})
	a.GetJSON(base+"?status=pending&mime=image&disk=local&sha256="+pic.SHA256[:9]).AssertOK().AssertJSONPath("data.total", 1).AssertJSONPath("data.items.0.can_delete", true)
	a.PatchJSON(base, keep).AssertOK()
	a.GetJSON(base+"?retained=1&status=unlinked").AssertOK().AssertJSONPath("data.total", 1).AssertJSONPath("data.stats.pending", 0)
	again := upload(a, "other.png", buf.Bytes())
	if again.FileID != pic.FileID {
		t.Fatal("duplicated original")
	}
	a.PutJSON("/admin/settings", payload{"title": "Test", "logo_id": again.ID}).AssertOK()
	a.GetJSON(base+"?retained=1&status=used&scope=logo").AssertOK().AssertJSONPath("data.total", 1).AssertJSONPath("data.items.0.reference_count", 1)
	a.GetJSON("/admin/attachments?all=true").AssertOK().AssertJSONPath("data.items.0.reference_count", 1)
	a.DeleteJSON(fmt.Sprintf("/admin/attachments/%d", again.ID)).AssertOK()
	a.DeleteJSON(remove).AssertOK().AssertJSONPath("data.skipped", 1)
	a.Get("/admin/site/logo").AssertOK()
	a.PutJSON("/admin/settings", payload{"title": "Test"}).AssertOK()
	a.GetJSON(base+"?retained=1").AssertOK().AssertJSONPath("data.items.0.can_delete", true)
	a.DeleteJSON(remove).AssertOK().AssertJSONPath("data.deleted", 1)
	c.Disk("local").AssertMissing(stored).AssertMissing(stored + ".thumb.jpg")
	c.AssertDatabaseCount("admin_files", 0).AssertDatabaseCount("admin_attachments", 0)
	c.AssertDatabaseHas("admin_operation_logs", db.Values{"resource": "files", "action": "destroy", "resource_id": pic.FileID})
}

func TestReviewTemporaryUploadsAndMissingLinks(t *testing.T) {
	c := inboxApp(t)
	a, id := signedIn(t, c, "owner")
	if _, err := db.Table("admin_users").WhereEq("id", id).Update(c.Context(), db.Values{"super_admin": true}); err != nil {
		t.Fatal(err)
	}
	item := personalUpload(a, "draft.png", []byte("temporary"))
	other := personalUpload(a, "old.png", []byte("legacy"))
	if _, err := db.Table("admin_attachments").WhereEq("id", other.ID).Update(c.Context(), db.Values{"scope": "legacy"}); err != nil {
		t.Fatal(err)
	}
	const base = "/admin/files"
	del := fmt.Sprintf("%s?ids=%d,%d", base, item.FileID, other.FileID)
	a.DeleteJSON(del).AssertOK().AssertJSONPath("data.skipped", 2)
	c.Travel(25 * time.Hour)
	a.GetJSON(base+"?status=unknown").AssertOK().AssertJSONPath("data.total", 1)
	if err := services.BindAttachments(c.Context(), "legacy_items", 2, []int64{other.ID, other.ID}); err != nil {
		t.Fatal(err)
	}
	if err := services.BindAttachments(c.Context(), "legacy_items", 2, []int64{other.ID}); err != nil {
		t.Fatal("repeat binding must be idempotent", err)
	}
	if err := services.BindAttachments(c.Context(), "other", 3, []int64{other.ID}); err == nil {
		t.Fatal("rebound existing use")
	}
	a.GetJSON(base+"?status=used").AssertOK().AssertJSONPath("data.total", 1)
	for _, keep := range []bool{true, false} {
		a.PatchJSON(base, payload{"ids": []int64{item.FileID}, "retained": keep}).AssertOK()
	}
	a.PostJSON(base+"/scan", payload{}).AssertOK().AssertJSONPath("data.pending", 1)
	a.DeleteJSON(del).AssertOK().AssertJSONPath("data.deleted", 1).AssertJSONPath("data.skipped", 1)
	c.AssertDatabaseCount("admin_files", 1).AssertDatabaseCount("admin_attachments", 1)
}

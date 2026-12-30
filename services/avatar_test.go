package services_test

import (
	"fmt"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func TestAvatarUsesPrivateReference(t *testing.T) {
	c := inboxApp(t)
	a, _ := signedIn(t, c, "Alice")
	b, _ := signedIn(t, c, "Bob")
	f := personalUpload(a, "icon.png", []byte("\x89PNG\r\n\x1a\nimage"))
	b.Get(f.URL).AssertStatus(404)
	b.PutJSON("/admin/profile", payload{"name": "Bob", "avatar_id": f.ID}).AssertStatus(404)
	b.PutJSON("/admin/profile", payload{"name": "Bob", "avatar": f.URL}).AssertStatus(422)
	a.PutJSON("/admin/profile", payload{"avatar_id": f.ID}).AssertOK()
	avatar := a.GetJSON("/admin/me").AssertOK().JSON[struct {
		Data models.AdminUser `json:"data"`
	}]().Data.Avatar
	if avatar == "" || avatar == f.URL {
		t.Fatal("profile must have a separate reference")
	}
	a.PutJSON("/admin/profile", payload{"name": "Alice", "bio": "工程师"}).AssertOK()
	a.GetJSON("/admin/me").AssertOK().AssertJSONPath("data.avatar", avatar)
	b.Get(avatar).AssertOK()
	b.Get(f.URL).AssertStatus(404)
	a.PutJSON("/admin/profile", payload{"avatar": ""}).AssertOK()
	a.GetJSON("/admin/me").AssertOK().AssertJSONPath("data.bio", "工程师").AssertJSONPath("data.avatar", "")
	b.Get(avatar).AssertStatus(404)
	a.Get(f.URL).AssertOK()
}

func TestProfileEditsOnlySubmittedPersonalFields(t *testing.T) {
	c := inboxApp(t)
	const path = "/admin/profile"
	c.PutJSON(path, payload{"bio": "未登录"}).AssertStatus(401)
	a, id := signedIn(t, c, "Alice")
	if _, err := model.Query[models.AdminUser]().WhereEq("id", id).Update(c.Context(), db.Values{"remark": "管理备注"}); err != nil {
		t.Fatal(err)
	}
	bio := strings.Repeat("中", 500)
	a.PutJSON(path, payload{
		"name": "张三", "email": "alice@example.org", "phone": "123", "gender": 2,
		"bio": bio, "remark": "覆盖", "super_admin": true,
	}).AssertOK()
	for _, raw := range []string{"https://example.org/avatar.png", "/media/expired", "/api/attachments/1/download", "/static/../media/image.png"} {
		a.PutJSON(path, payload{"avatar": raw}).AssertStatus(422)
	}
	a.PutJSON(path, payload{"avatar": "/images/avatar.png"}).AssertOK()
	a.PutJSON(path, payload{"name": ""}).AssertStatus(422)
	a.PutJSON(path, payload{"bio": bio + "文"}).AssertStatus(422)
	a.PutJSON(path, payload{"gender": 3}).AssertStatus(422)
	a.GetJSON("/admin/me").AssertOK().AssertJSONPath("data.bio", bio).AssertJSONPath("data.name", "张三")
	c.AssertDatabaseHas("admin_users", db.Values{
		"id": id, "email": "alice@example.org", "phone": "123", "gender": 2, "super_admin": false,
		"avatar": "/images/avatar.png", "remark": "管理备注",
	})
	a.PutJSON(path, payload{"bio": "", "email": "", "phone": "", "gender": 0, "avatar_id": 0}).AssertOK()
	c.AssertDatabaseHas("admin_users", db.Values{
		"id": id, "name": "张三", "bio": "", "email": "", "phone": "", "gender": 0, "avatar": "", "remark": "管理备注",
	})
	log := a.GetJSON("/admin/me/operation-logs").AssertOK().AssertDontSee(bio).JSON[struct {
		Data handlers.Page[models.AdminOperationSummary] `json:"data"`
	}]().Data.Items[0]
	a.GetJSON(fmt.Sprintf("/admin/me/operation-logs/%d", log.ID)).AssertOK().AssertJSONPath("data.before.bio", bio).AssertJSONPath("data.after.bio", "")
}

func TestSharedAvatarOnCreateAndUpdate(t *testing.T) {
	c := inboxApp(t)
	owner, ownerID := signedIn(t, c, "Owner")
	staff, staffID := signedIn(t, c, "Staff")
	viewer, _ := signedIn(t, c, "Viewer")
	grantAttachments(t, c, staffID)
	if _, err := model.Query[models.AdminUser]().WhereEq("id", ownerID).Update(c.Context(), db.Values{"super_admin": true}); err != nil {
		t.Fatal(err)
	}
	image := upload(staff, "brand.png", []byte("\x89PNG\r\n\x1a\nshared"))
	other := upload(staff, "other.png", []byte("\x89PNG\r\n\x1a\nother"))
	private := personalUpload(staff, "private.png", []byte("\x89PNG\r\n\x1a\nprivate"))
	text := upload(staff, "notes.txt", []byte("not an image"))
	const base = "/admin/users"
	input := payload{"name": "New", "username": "new", "password": "654321", "avatar_id": private.ID}
	owner.PostJSON(base, input).AssertStatus(404)
	input["avatar_id"] = text.ID
	owner.PostJSON(base, input).AssertStatus(422)
	c.AssertDatabaseCount("admin_users", 3)
	input["avatar_id"] = image.ID
	user := owner.PostJSON(base, input).AssertOK().JSON[struct {
		Data models.AdminUser `json:"data"`
	}]().Data
	if user.Avatar == "" || user.Avatar == image.URL {
		t.Fatal("missing distinct avatar reference")
	}
	c.AssertDatabaseHas("admin_attachments", db.Values{"user_id": user.ID, "scope": "avatar", "file_id": image.FileID, "resource_table": "admin_users", "resource_id": user.ID})
	viewer.Get(user.Avatar).AssertOK().AssertSee("shared")
	viewer.Get(image.URL).AssertStatus(404)
	userURL := fmt.Sprintf("%s/%d", base, user.ID)
	deleteURL := fmt.Sprintf("/admin/attachments/%d", image.ID)
	owner.DeleteJSON(deleteURL).AssertOK()
	owner.Get(image.URL).AssertStatus(404)
	viewer.Get(user.Avatar).AssertOK().AssertSee("shared")
	owner.Get(other.URL).AssertOK()
	staff.PatchJSON(userURL, payload{"avatar_id": other.ID}).AssertStatus(403)
	owner.PatchJSON(userURL, payload{"avatar": other.URL}).AssertStatus(422)
	owner.PatchJSON(userURL, payload{"avatar_id": private.ID}).AssertStatus(404)
	owner.PatchJSON(fmt.Sprintf("%s/%d", base, staffID), payload{"avatar_id": private.ID}).AssertStatus(404)
	owner.PatchJSON(userURL, payload{"name": "Renamed"}).AssertOK().AssertJSONPath("data.avatar", user.Avatar)
	viewer.Get(user.Avatar).AssertOK()
	const external = "https://example.org/avatar.png"
	owner.PatchJSON(userURL, payload{"avatar": external}).AssertStatus(422)
	viewer.Get(user.Avatar).AssertOK()
	owner.PatchJSON(userURL, payload{"avatar_id": other.ID}).AssertOK()
	viewer.Get(user.Avatar).AssertStatus(404)
	c.AssertDatabaseHas("admin_attachments", db.Values{"user_id": user.ID, "scope": "avatar", "file_id": other.FileID})
	owner.DeleteJSON(userURL).AssertOK()
	owner.DeleteJSON(fmt.Sprintf("/admin/attachments/%d", other.ID)).AssertOK()
}

func TestLogoSurvivesLibraryDeletion(t *testing.T) {
	c := inboxApp(t)
	a, id := signedIn(t, c, "Owner")
	b, staffID := signedIn(t, c, "Staff")
	grantAttachments(t, c, staffID)
	if _, err := model.Query[models.AdminUser]().WhereEq("id", id).Update(c.Context(), db.Values{"super_admin": true}); err != nil {
		t.Fatal(err)
	}
	first := upload(b, "brand.png", []byte("\x89PNG\r\n\x1a\nfirst logo"))
	next := upload(b, "new.png", []byte("\x89PNG\r\n\x1a\nsecond logo"))
	private := personalUpload(b, "private.png", []byte("\x89PNG\r\n\x1a\nprivate"))
	const settings = "/admin/settings"
	const logo = "/admin/site/logo"
	save := func(image models.AdminAttachment) string {
		t.Helper()
		result := a.PutJSON(settings, payload{"title": "站点", "logo_id": image.ID}).AssertOK().JSON[struct {
			Data services.SiteSettings `json:"data"`
		}]().Data
		if !strings.HasPrefix(result.Logo, logo+"?v=") {
			t.Fatal(result.Logo)
		}
		c.GetJSON("/admin/site").AssertOK().AssertJSONPath("data.logo", result.Logo)
		site, err := model.Query[models.AdminSetting]().WhereEq("key", "site").First(c.Context())
		if err != nil {
			t.Fatal(err)
		}
		c.AssertDatabaseHas("admin_attachments", db.Values{"scope": "logo", "user_id": 0, "file_id": image.FileID, "resource_table": "admin_settings", "resource_id": site.ID})
		return result.Logo
	}
	c.Get(logo).AssertStatus(404)
	b.PutJSON(settings, payload{"title": "站点", "logo_id": first.ID}).AssertStatus(403)
	oldURL := save(first)
	c.Get(oldURL).AssertOK().AssertSee("first logo")
	c.Get(first.URL).AssertStatus(401)
	a.DeleteJSON(fmt.Sprintf("/admin/attachments/%d", first.ID)).AssertOK()
	c.Get(oldURL).AssertOK().AssertSee("first logo")
	a.PutJSON(settings, payload{"title": "站点", "logo_id": private.ID}).AssertStatus(404)
	a.PutJSON(settings, payload{"title": "站点", "logo": private.URL}).AssertStatus(422)
	c.Get(fmt.Sprintf("%s?v=%d", logo, private.ID)).AssertOK().AssertSee("first logo").AssertDontSee("private")
	newURL := save(next)
	if oldURL == newURL {
		t.Fatal("logo version did not change")
	}
	c.Get(oldURL).AssertOK().AssertSee("second logo").AssertDontSee("first logo")
	c.Get(newURL).AssertOK().AssertSee("second logo")
	a.DeleteJSON(fmt.Sprintf("/admin/attachments?ids=%d", next.ID)).AssertOK()
	const external = "https://example.org/brand.svg"
	a.PutJSON(settings, payload{"title": "站点", "logo": external}).AssertStatus(422)
	c.GetJSON("/admin/site").AssertOK().AssertJSONPath("data.logo", newURL)
	c.Get(newURL).AssertOK().AssertSee("second logo")
	a.PutJSON(settings, payload{"title": "站点", "logo": ""}).AssertOK()
	c.Get(newURL).AssertStatus(404)
}

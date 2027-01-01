package services_test

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"net/url"
	"strconv"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/schema"
	"go.laravel.com/storage"
	"go.laravel.com/web"
	"go.laravel.com/webtest"

	admin "github.com/dawnim/laravel-go-server"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/routes"
	"github.com/dawnim/laravel-go-server/services"
)

type payload = map[string]any

func inboxApp(t *testing.T) *laraveltest.Client {
	t.Helper()
	return laraveltest.New(t, laravel.Options{Packages: []laravel.Package{admin.New()}, Drivers: []db.Driver{sqlite.Driver}, Routes: laravel.Routes{API: func(router *routing.Router, _ *config.Config) {
		routes.UserAttachments(router, func(r *web.Request) services.Owner {
			if r.BearerToken() == "customer-two" {
				return services.Owner{ID: 2, Type: "user"}
			}
			if r.BearerToken() == "customer-one" {
				return services.Owner{ID: 1, Type: "user", MaxSize: 64, MimeTypes: []string{"text/plain"}, MaxPreflight: 1}
			}
			return services.Owner{}
		})
	}}}, laraveltest.Env(map[string]string{
		"APP_ENV": "testing", "APP_DEBUG": "true", "DATABASE_URL": "sqlite::memory:", "CACHE_STORE": "memory", "SESSION_DRIVER": "memory", "QUEUE_CONNECTION": "sync", "BROADCAST_CONNECTION": "discard", "FILESYSTEM_DISK": "local",
	}), laraveltest.RefreshDatabase, laraveltest.FakeDisk("local"))
}

func signedIn(t *testing.T, c *laraveltest.Client, name string) (*laraveltest.Client, int64) {
	t.Helper()
	u := models.AdminUser{Name: name, Username: name, Status: 1, RoleIDs: db.NewJSON([]int64{}), PositionIDs: db.NewJSON([]int64{})}
	if err := model.Create(c.Context(), &u); err != nil {
		t.Fatal(err)
	}
	token, err := services.StartSession(c.Context(), u.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	return c.WithToken(token), u.ID
}

func upload(c *laraveltest.Client, name string, content []byte) models.AdminAttachment {
	return c.Upload("/admin/attachments", nil, webtest.File{Field: "file", Name: name, Content: content}).AssertOK().JSON[struct {
		Data models.AdminAttachment `json:"data"`
	}]().Data
}

func TestAttachmentDetectsAVIFFromContent(t *testing.T) {
	c := inboxApp(t)
	a, _ := signedIn(t, c, "alice")
	img := personalUpload(a, "opaque.bin", []byte("\x00\x00\x00\x18ftypavif\x00\x00\x00\x00avifmif1"))
	if img.Mime != "image/avif" {
		t.Fatal(img.Mime)
	}
	assertLocalFile(t, c, img.SHA256, ".avif")
}

func TestLargeImageThumbnails(t *testing.T) {
	c := inboxApp(t)
	a, _ := signedIn(t, c, "Alice")
	ctx := c.Context()
	for _, tc := range []struct {
		name          string
		width, height int
		preview       bool
	}{
		{"photo.jpg", 5712, 3213, true},
		{"oversized.jpg", 5001, 5000, false},
		{"photo.png", 5712, 3213, false},
	} {
		var data bytes.Buffer
		src := image.NewGray(image.Rect(0, 0, tc.width, tc.height))
		var err error
		if tc.name == "photo.png" {
			err = png.Encode(&data, src)
		} else {
			err = jpeg.Encode(&data, src, nil)
		}
		if err != nil {
			t.Fatal(err)
		}
		item := personalUpload(a, tc.name, data.Bytes())
		file, err := model.Find[models.AdminFile](ctx, item.FileID)
		if err != nil || file.Width != tc.width || file.Height != tc.height || (file.Thumbnail != "") != tc.preview {
			t.Fatalf("%s: %+v %v", tc.name, file, err)
		}
		if tc.preview {
			b, err := storage.From(ctx).Get(ctx, file.Thumbnail)
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := jpeg.DecodeConfig(bytes.NewReader(b))
			if err != nil || cfg.Width != 640 || cfg.Height != 360 {
				t.Fatalf("thumbnail: %+v %v", cfg, err)
			}
		}
	}
}

func assertLocalFile(t *testing.T, c *laraveltest.Client, checksum, extension string) string {
	t.Helper()
	path := "admin/files/" + checksum[:2] + "/" + checksum + extension
	c.AssertDatabaseHas("admin_files", db.Values{"sha256": checksum, "disk": "local", "path": path})
	c.Disk("local").AssertExists(path)
	return path
}

func TestLocalFileExtensions(t *testing.T) {
	c := inboxApp(t)
	a, _ := signedIn(t, c, "alice")
	for _, tc := range []struct{ name, data, ext string }{
		{"picture.txt", "\x89PNG\r\n\x1a\n", ".png"},
		{"photo", "\xff\xd8\xff\xe0", ".jpg"},
		{"notes.MD", "# Notes", ".md"},
		{"archive.DAT", "\x00\x80\xff\x00", ".dat"},
		{"unknown", "\x00\x80\xff\x01", ".bin"},
	} {
		item := personalUpload(a, tc.name, []byte(tc.data))
		assertLocalFile(t, c, item.SHA256, tc.ext)
	}
}

func personalUpload(c *laraveltest.Client, name string, content []byte) models.AdminAttachment {
	return c.Upload("/admin/attachments", url.Values{"scope": {"personal"}}, webtest.File{Field: "file", Name: name, Content: content}).AssertOK().JSON[struct {
		Data models.AdminAttachment `json:"data"`
	}]().Data
}

func TestAttachmentOwnershipDeduplicationAndCollection(t *testing.T) {
	c := inboxApp(t)
	a, alice := signedIn(t, c, "Alice")
	b, bob := signedIn(t, c, "Bob")
	grantAttachments(t, c, alice, bob)
	content := []byte("private file")
	item := upload(a, "a.txt", content)
	stored := assertLocalFile(t, c, item.SHA256, ".txt")
	if item.SHA256 != fmt.Sprintf("%x", sha256.Sum256(content)) {
		t.Fatal("wrong checksum", item)
	}
	req := payload{"files": []any{payload{"name": "again.txt", "size": len(content), "sha256": item.SHA256}}}
	b.PostJSON("/admin/attachments/preflight", req).AssertOK().AssertJSONPath("data.items.0.id", item.ID).AssertJSONPath("data.items.0.reused", true)
	b.Get(item.URL).AssertOK().AssertSee("private file")
	a.PostJSON("/admin/attachments/preflight", req).AssertOK().AssertJSONPath("data.items.0.name", "a.txt")
	bFile := upload(b, "b.txt", content)
	if !bFile.Reused || bFile.ID != item.ID || bFile.UserID != alice || bFile.CategoryID != item.CategoryID {
		t.Fatal("duplicate upload must return original", bFile)
	}
	c.AssertDatabaseCount("admin_files", 1).AssertDatabaseCount("admin_attachments", 1)
	a.GetJSON("/admin/attachments").AssertOK().AssertJSONPath("data.total", 1).AssertJSONPath("data.items.0.size", len(content))
	b.GetJSON("/admin/attachments").AssertOK().AssertJSONPath("data.total", 1)
	b.PutJSON(fmt.Sprintf("/admin/attachments/%d", item.ID), payload{"name": "renamed.txt", "category_id": 0}).AssertOK().AssertJSONPath("data.name", "renamed.txt")
	b.DeleteJSON(fmt.Sprintf("/admin/attachments/%d", item.ID)).AssertOK()
	a.Get(item.URL).AssertStatus(404)
	c.AssertDatabaseCount("admin_attachments", 0)
	if pending, err := services.ScanFiles(c.Context()); err != nil || pending != 0 {
		t.Fatal(err)
	}
	c.AssertDatabaseCount("admin_files", 1)
	c.Travel(25 * time.Hour)
	if pending, err := services.ScanFiles(c.Context()); err != nil || pending != 1 {
		t.Fatal(pending, err)
	}
	c.AssertDatabaseCount("admin_files", 1)
	c.Disk("local").AssertExists(stored)
}

func TestUploadResumptionAndSHA256(t *testing.T) {
	c := inboxApp(t)
	a, alice := signedIn(t, c, "Alice")
	b, bob := signedIn(t, c, "Bob")
	grantAttachments(t, c, alice, bob)
	data := bytes.Repeat([]byte("z"), services.UploadPartSize+3)
	checksum := fmt.Sprintf("%x", sha256.Sum256(data))
	info := services.FileInfo{SHA256: checksum, Name: "file.txt", Size: int64(len(data))}
	const base = "/admin/attachments/uploads"
	a.PostJSON(base, info).AssertOK().AssertJSONPath("data.parts", 2)
	form := url.Values{"size": {strconv.Itoa(len(data))}}
	add := func(i int, body []byte) *webtest.Response {
		return a.Upload(fmt.Sprintf("%s/%s/%d", base, checksum, i), form, webtest.File{Field: "file", Name: "part", Content: body})
	}
	add(1, []byte("bad")).AssertOK()
	a.PostJSON(base, info).AssertOK().AssertJSONPath("data.uploaded.0", 1)
	b.PostJSON(base, info).AssertOK().AssertJSONPath("data.uploaded", []int{})
	a.PostJSON(base+"/complete", info).AssertStatus(422)
	add(0, data[:services.UploadPartSize]).AssertOK()
	a.PostJSON(base+"/complete", info).AssertStatus(422)
	c.AssertDatabaseCount("admin_files", 0)
	a.PostJSON(base, info).AssertOK().AssertJSONPath("data.uploaded", []int{})
	add(0, data[:services.UploadPartSize]).AssertOK()
	add(1, data[services.UploadPartSize:]).AssertOK()
	a.PostJSON(base+"/complete", info).AssertOK().AssertJSONPath("data.sha256", checksum)
	assertLocalFile(t, c, checksum, ".txt")
	a.PostJSON(base, info).AssertOK().AssertJSONPath("data.uploaded", []int{})
	c.AssertDatabaseCount("admin_files", 1)
}

func TestAttachmentSeparateUsersWithIdenticalNumericIDs(t *testing.T) {
	c := inboxApp(t)
	a, id := signedIn(t, c, "Alice")
	if id != 1 {
		t.Fatalf("expected first administrator id, got %d", id)
	}
	grantAttachments(t, c, id)
	c.GetJSON("/api/attachments").AssertStatus(401)
	u := c.WithToken("customer-one")
	data := []byte("shared content")
	item := upload(a, "admin.txt", data)
	u.PostJSON("/api/attachments/preflight", payload{"files": []any{payload{"name": "private.txt", "size": len(data), "sha256": item.SHA256}}}).AssertOK().AssertJSONPath("data.items.0", nil)
	u.Get(fmt.Sprintf("/api/attachments/%d/download", item.ID)).AssertStatus(404)
	res := u.Upload("/api/attachments", nil, webtest.File{Field: "file", Name: "user.txt", Content: data}).
		AssertOK().AssertJSONMissingPath("data.user_id").AssertJSONMissingPath("data.resource_id").AssertJSONMissingPath("data.resource_table")
	own := res.JSON[struct {
		Data models.AdminAttachment `json:"data"`
	}]().Data
	if own.OwnerType != "user" || own.ID == item.ID {
		t.Fatal(own)
	}
	u.Get(own.URL).AssertOK().AssertSee("shared content")
	res.AssertJSONPath("data.url", fmt.Sprintf("/api/attachments/%d/download", own.ID))
	u.PostJSON("/api/attachments/preflight", payload{"files": []any{payload{"name": "user.txt", "size": len(data), "sha256": item.SHA256}}}).
		AssertOK().AssertJSONPath("data.items.0.id", own.ID).AssertJSONMissingPath("data.items.0.user_id")
	u.Upload("/api/attachments", nil, webtest.File{Field: "file", Name: "again.txt", Content: data}).AssertOK().AssertJSONPath("data.id", own.ID)
	other := c.WithToken("customer-two")
	other.Get(own.URL).AssertStatus(404)
	other.PostJSON("/api/attachments/preflight", payload{"files": []any{payload{"name": "again.txt", "size": len(data), "sha256": item.SHA256}}}).AssertOK().AssertJSONPath("data.items.0", nil)
	other.Upload("/api/attachments", nil, webtest.File{Field: "file", Name: "other.txt", Content: data}).AssertOK().AssertJSONMissingPath("data.user_id")
	c.AssertDatabaseHas("admin_attachments", db.Values{"name": "other.txt", "user_id": 2, "owner_type": "user"})
	other.GetJSON("/api/attachments").AssertOK().AssertJSONPath("data.total", 1)
	c.AssertDatabaseCount("admin_attachments", 3)
	a.Get(fmt.Sprintf("/admin/attachments/%d/download", own.ID)).AssertStatus(404)
	u.PutJSON(fmt.Sprintf("/api/attachments/%d", own.ID), payload{"name": "customer.txt"}).AssertOK().AssertJSONMissingPath("data.user_id")
	u.GetJSON("/api/attachments?all=true").AssertOK().AssertJSONPath("data.total", 1).
		AssertJSONMissingPath("data.items.0.user_id").AssertJSONMissingPath("data.items.0.resource_id").AssertJSONMissingPath("data.items.0.resource_table")
	c.AssertDatabaseCount("admin_files", 1)
}

func TestUserAttachmentLimits(t *testing.T) {
	c := inboxApp(t)
	u := c.WithToken("customer-one")
	const path = "/api/attachments"
	png := []byte("\x89PNG\r\n\x1a\n")
	// A misleading extension must not bypass server-side type detection.
	u.Upload(path, nil, webtest.File{Field: "file", Name: "image.txt", Content: png}).AssertStatus(422)
	u.Upload(path, nil, webtest.File{Field: "file", Name: "large.txt", Content: bytes.Repeat([]byte("a"), 65)}).AssertStatus(422)
	file := services.FileInfo{Name: "large.txt", SHA256: fmt.Sprintf("%x", sha256.Sum256(png)), Size: 65}
	u.PostJSON(path+"/uploads", file).AssertStatus(422)
	file.Size = int64(len(png))
	u.PostJSON(path+"/preflight", payload{"files": []services.FileInfo{file, file}}).AssertStatus(422)
	u.Upload(path+"/uploads/"+file.SHA256+"/0", url.Values{"size": {strconv.Itoa(len(png))}}, webtest.File{Field: "file", Name: "part", Content: png}).AssertOK()
	u.PostJSON(path+"/uploads/complete", file).AssertStatus(422)
	c.AssertDatabaseCount("admin_files", 0)
}

func grantAttachments(t *testing.T, c *laraveltest.Client, users ...int64) {
	t.Helper()
	role := models.AdminRole{Name: "附件管理员", Code: "files", Scope: "self", Status: 1, Permissions: db.NewJSON([]string{"admin.attachments.index", "admin.attachments.store", "admin.attachments.update", "admin.attachments.download", "admin.attachments.destroy", "admin.attachments.categories"}), DepartmentIDs: db.NewJSON([]int64{})}
	if err := model.Create(c.Context(), &role); err != nil {
		t.Fatal(err)
	}
	if _, err := model.Query[models.AdminUser]().WhereIn("id", users).Update(c.Context(), db.Values{"role_ids": db.NewJSON([]int64{role.ID})}); err != nil {
		t.Fatal(err)
	}
}

func TestAttachmentManagementPermission(t *testing.T) {
	c := inboxApp(t)
	a, alice := signedIn(t, c, "Alice")
	personal := personalUpload(a, "avatar.png", []byte("avatar"))
	a.Get(personal.URL).AssertOK()
	a.GetJSON("/admin/attachments").AssertStatus(403)
	a.Upload("/admin/attachments", nil, webtest.File{Field: "file", Name: "x.png", Content: []byte("x")}).AssertStatus(403)
	b, bob := signedIn(t, c, "Bob")
	grantAttachments(t, c, bob)
	b.GetJSON("/admin/attachments").AssertOK().AssertJSONPath("data.total", 0)
	b.Get(personal.URL).AssertStatus(404)
	file := upload(b, "shared.png", []byte("shared"))
	path := fmt.Sprintf("/admin/attachments/%d", file.ID)
	role := models.AdminRole{Name: "只读", Code: "reader", Status: 1, Scope: "self", Permissions: db.NewJSON([]string{"admin.attachments.index"}), DepartmentIDs: db.NewJSON([]int64{})}
	if err := model.Create(c.Context(), &role); err != nil {
		t.Fatal(err)
	}
	if _, err := model.Query[models.AdminUser]().WhereEq("id", alice).Update(c.Context(), db.Values{"role_ids": db.NewJSON([]int64{role.ID})}); err != nil {
		t.Fatal(err)
	}
	a.GetJSON("/admin/attachments").AssertOK().AssertJSONPath("data.total", 1)
	a.Get(file.URL).AssertStatus(404)
	a.PostJSON("/admin/attachment-categories", payload{"name": "禁止"}).AssertStatus(403)
	a.PutJSON(path, payload{"name": "rename.png"}).AssertStatus(403)
	a.DeleteJSON(path).AssertStatus(403)
	a.PostJSON("/admin/attachments/preflight", payload{"files": []any{payload{"name": "x.png", "size": file.Size, "sha256": file.SHA256}}}).AssertStatus(403)
	a.Get(personal.URL).AssertOK()
}

func TestAttachmentCategoryOwnership(t *testing.T) {
	c := inboxApp(t)
	a, alice := signedIn(t, c, "Alice")
	b, bob := signedIn(t, c, "Bob")
	u := c.WithToken("customer-one")
	const categories = "/admin/attachment-categories"
	a.GetJSON(categories).AssertStatus(403)
	grantAttachments(t, c, alice, bob)
	item := a.PostJSON(categories, payload{"name": "合同"}).AssertOK().JSON[struct {
		Data models.AdminAttachmentCategory `json:"data"`
	}]().Data
	path := fmt.Sprintf("%s/%d", categories, item.ID)
	a.PostJSON(categories, payload{"name": "合同"}).AssertStatus(422)
	b.PutJSON(path, payload{"name": "Alice"}).AssertOK()
	u.DeleteJSON(fmt.Sprintf("/api/attachment-categories/%d", item.ID)).AssertStatus(404)
	u.PostJSON("/api/attachment-categories", payload{"name": "合同"}).AssertOK()
	a.PutJSON(path, payload{"name": "票据"}).AssertOK().AssertJSONPath("data.name", "票据")
	file := webtest.File{Field: "file", Name: "bill.txt", Content: []byte("123")}
	data := url.Values{"category_id": {strconv.FormatInt(item.ID, 10)}}
	b.Upload("/admin/attachments", data, file).AssertOK().AssertJSONPath("data.category_id", item.ID)
	a.Upload("/admin/attachments", nil, file).AssertOK().AssertJSONPath("data.category_id", item.ID)
	a.Upload("/admin/attachments", url.Values{"category_id": {"0"}}, webtest.File{Field: "file", Name: "other.txt", Content: []byte("other")}).AssertOK()
	a.GetJSON(categories).AssertOK().AssertJSONPath("data.items.6.count", 1).AssertJSONPath("data.total", 2).AssertJSONPath("data.uncategorized", 1)
	a.DeleteJSON(path).AssertOK()
	a.GetJSON(categories).AssertOK().AssertJSONPath("data.uncategorized", 2)
	a.GetJSON("/admin/attachments?category_id=0").AssertOK().AssertJSONPath("data.total", 2)
}

func TestImagePickerRestoresSharedImagesOnly(t *testing.T) {
	c := inboxApp(t)
	a, alice := signedIn(t, c, "Alice")
	b, bob := signedIn(t, c, "Bob")
	grantAttachments(t, c, alice, bob)
	body := []byte("\x89PNG\r\n\x1a\nshared")
	image := upload(a, "shared.png", body)
	private := personalUpload(a, "private.png", body)
	const path = "/admin/attachments?images=true&current_ref="
	b.GetJSON(path+strconv.FormatInt(private.ID, 10)).AssertOK().AssertJSONPath("data.selected_id", 0)
	a.PutJSON("/admin/profile", payload{"avatar_id": image.ID}).AssertOK()
	ref, err := model.Query[models.AdminAttachment]().WhereEq("scope", "avatar").Value[int64](c.Context(), "id")
	if err != nil {
		t.Fatal(err)
	}
	b.GetJSON(path+strconv.FormatInt(ref, 10)).AssertOK().AssertJSONPath("data.selected_id", image.ID)
	if _, err := model.Query[models.AdminUser]().WhereEq("id", alice).Update(c.Context(), db.Values{"super_admin": true}); err != nil {
		t.Fatal(err)
	}
	a.PutJSON("/admin/settings", payload{"title": "测试", "logo_id": image.ID}).AssertOK()
	logo, err := model.Query[models.AdminAttachment]().WhereEq("scope", "logo").Value[int64](c.Context(), "id")
	if err != nil {
		t.Fatal(err)
	}
	b.GetJSON(path+strconv.FormatInt(logo, 10)).AssertOK().AssertJSONPath("data.selected_id", image.ID)
}

func TestAttachmentCategoryHierarchy(t *testing.T) {
	c := inboxApp(t)
	a, alice := signedIn(t, c, "Alice")
	grantAttachments(t, c, alice)
	const categories = "/admin/attachment-categories"
	type response struct {
		Data models.AdminAttachmentCategory `json:"data"`
	}
	root := a.PostJSON(categories, payload{"name": "合同", "sort": 2}).AssertOK().JSON[response]().Data
	child := a.PostJSON(categories, payload{"name": "草案", "parent_id": root.ID, "sort": 5}).AssertOK().JSON[response]().Data
	a.GetJSON(categories).AssertOK().AssertJSONPath("data.items.0.id", root.ID).AssertJSONPath("data.items.1.parent_id", root.ID)
	c.WithToken("customer-one").PostJSON("/api/attachment-categories", payload{"name": "子分类", "parent_id": root.ID}).AssertStatus(404)
	path := fmt.Sprintf("%s/%d", categories, root.ID)
	a.PutJSON(path, payload{"name": "合同", "parent_id": root.ID}).AssertStatus(422)
	a.PutJSON(path, payload{"name": "合同", "parent_id": child.ID}).AssertStatus(422)
	a.DeleteJSON(path).AssertStatus(409)
	childPath := fmt.Sprintf("%s/%d", categories, child.ID)
	a.PutJSON(childPath, payload{"name": "草稿"}).AssertOK().AssertJSONPath("data.parent_id", root.ID).AssertJSONPath("data.sort", 5)
	a.PutJSON(childPath, payload{"name": "草稿", "parent_id": 0}).AssertOK().AssertJSONPath("data.parent_id", 0)
	a.DeleteJSON(path).AssertOK()
}

func TestAttachmentFiltersAndSelection(t *testing.T) {
	c := inboxApp(t)
	a, alice := signedIn(t, c, "Alice")
	b, bob := signedIn(t, c, "Bob")
	grantAttachments(t, c, alice, bob)
	const base = "/admin/attachments"
	const categories = "/admin/attachment-categories"
	group := a.PostJSON(categories, payload{"name": "相册"}).AssertOK().JSON[struct {
		Data models.AdminAttachmentCategory `json:"data"`
	}]().Data
	png := upload(a, "example.png", []byte("\x89PNG\r\n\x1a\n"))
	plain := upload(a, "file.txt", []byte("text"))
	other := personalUpload(b, "other.txt", []byte("private"))
	a.GetJSON("/admin/attachment-disks").AssertOK().AssertJSONPath("data", []string{"local"})
	a.GetJSON(categories).AssertOK().AssertJSONPath("data.items.0.name", "图片").AssertJSONPath("data.items.0.count", 1).AssertJSONPath("data.items.3.name", "文档").AssertJSONPath("data.items.3.count", 1)
	a.GetJSON(base+"?images=true&per_page=1").AssertOK().AssertJSONPath("data.total", 1).AssertJSONPath("data.items.0.id", png.ID)
	a.GetJSON(base+"?disk=local&sort_by=created_at&sort_order=asc").AssertOK().AssertJSONPath("data.items.0.name", "example.png")
	a.GetJSON(base+"?disk=oss").AssertOK().AssertJSONPath("data.total", 0)
	input := payload{"ids": []int64{png.ID, other.ID}, "category_id": group.ID}
	a.PatchJSON(base, input).AssertStatus(404)
	a.DeleteJSON(base + "?ids=1,bad").AssertStatus(422)
	a.DeleteJSON(fmt.Sprintf("%s?ids=%d,%d", base, png.ID, other.ID)).AssertStatus(404)
	a.GetJSON(base+"?category_id=0").AssertOK().AssertJSONPath("data.total", 0)
	input["ids"] = []int64{png.ID, plain.ID}
	a.PatchJSON(base, input).AssertOK()
	a.GetJSON(fmt.Sprintf("%s?category_id=%d", base, group.ID)).AssertOK().AssertJSONPath("data.total", 2)
	a.DeleteJSON(fmt.Sprintf("%s?ids=%d,%d", base, png.ID, plain.ID)).AssertOK()
	a.GetJSON(base).AssertOK().AssertJSONPath("data.total", 0)
	b.Get(other.URL).AssertOK()
}

func TestUserLibraryRequiresSiteWideAttachmentPermissions(t *testing.T) {
	c := inboxApp(t)
	a, uid := signedIn(t, c, "Alice")
	grantAttachments(t, c, uid)
	guest := c.WithToken("customer-one")
	file := guest.Upload("/api/attachments", nil, webtest.File{Field: "file", Name: "sample.txt", Content: []byte("customer file")}).AssertOK().JSON[struct {
		Data models.AdminAttachment `json:"data"`
	}]().Data
	path := fmt.Sprintf("/admin/attachments/%d/download", file.ID)
	a.GetJSON("/admin/attachments?all=true").AssertOK().AssertJSONPath("data.total", 0)
	a.Get(path).AssertStatus(404)
	c.Get(path).AssertStatus(401)
	share := fmt.Sprintf("/admin/attachments/%d/share", file.ID)
	a.PostJSON(share, nil).AssertStatus(403)
	role := db.Table("admin_roles").WhereEq("code", "files")
	permissions := db.NewJSON([]string{"admin.attachments.index", "admin.attachments.download", "admin.attachments.share", "admin.attachments.update", "admin.attachments.destroy"})
	if _, err := role.Update(c.Context(), db.Values{"permissions": permissions}); err != nil {
		t.Fatal(err)
	}
	a.PostJSON(share, nil).AssertStatus(404)
	a.DeleteJSON(share).AssertStatus(404)
	guest.GetJSON("/api/attachments?all=true").AssertOK().AssertJSONPath("data.total", 1)
	if _, err := role.Update(c.Context(), db.Values{"scope": "all"}); err != nil {
		t.Fatal(err)
	}
	a.Get(path).AssertOK().AssertSee("customer file")
	a.PostJSON(share, nil).AssertOK()
	a.DeleteJSON(share).AssertStatus(204)
	a.PatchJSON("/admin/attachments?all=true", payload{"ids": []int64{file.ID}, "category_id": 0}).AssertStatus(404)
	a.GetJSON("/admin/attachment-disks").AssertOK().AssertJSONPath("data", []string{})
	a.GetJSON("/admin/attachment-disks?all=true").AssertOK().AssertJSONPath("data", []string{"local"})
	a.DeleteJSON(fmt.Sprintf("/admin/attachments/%d", file.ID)).AssertStatus(404)
	guest.Get(file.URL).AssertOK()
}

func TestUserLibraryCategoriesArePrivate(t *testing.T) {
	c := inboxApp(t)
	ctx := c.Context()
	if err := schema.Create(ctx, "users", func(table *schema.Blueprint) {
		table.ID()
		table.String("name")
	}); err != nil {
		t.Fatal(err)
	}
	admin, uid := signedIn(t, c, "Alice")
	if _, err := model.Query[models.AdminUser]().WhereEq("id", uid).Update(ctx, db.Values{"super_admin": true}); err != nil {
		t.Fatal(err)
	}
	user := c.WithToken("customer-two")
	private := user.PostJSON("/api/attachment-categories", payload{"name": "我的相册"}).AssertOK().JSON[struct {
		Data models.AdminAttachmentCategory `json:"data"`
	}]().Data
	photo := webtest.FakeImage("file", "photo.png", 32, 32)
	file := user.Upload("/api/attachments", url.Values{"category_id": {fmt.Sprint(private.ID)}}, photo).AssertOK().JSON[struct {
		Data models.AdminAttachment `json:"data"`
	}]().Data
	detail := fmt.Sprintf("/admin/files/%d", file.FileID)
	admin.GetJSON(detail).AssertOK().AssertJSONPath("data.attachments.0.category_id", 0).AssertJSONPath("data.attachments.0.user_id", 2)
	admin.Get(detail + "/preview").AssertOK()
	reviewer, id := signedIn(t, c, "Reviewer")
	grantAttachments(t, c, id)
	if _, err := db.Table("admin_roles").WhereEq("code", "files").Update(ctx, db.Values{
		"scope": "all", "permissions": db.NewJSON([]string{"admin.files.index", "admin.attachments.download"}),
	}); err != nil {
		t.Fatal(err)
	}
	reviewer.GetJSON("/admin/files").AssertOK().AssertJSONPath("data.items.0.url", "")
	reviewer.GetJSON(detail).AssertOK().AssertJSONMissingPath("data.attachments.0.user_id").AssertDontSee("photo.png")
	reviewer.Get(detail + "/preview").AssertNotFound()
	user.Upload("/api/attachments", nil, photo).AssertOK().AssertJSONPath("data.category_id", private.ID)
	user.Upload("/api/attachments", nil, webtest.File{Field: "file", Name: "backup.ZIP", Content: []byte("unknown")}).AssertOK()
	admin.Upload("/admin/attachments", url.Values{"category_id": {"0"}}, photo).AssertOK()
	reviewer.Get(detail + "/preview").AssertOK()

	const library = "/admin/attachments?all=true&summary=true"
	categories := admin.GetJSON("/admin/attachment-categories?all=true").AssertOK().
		AssertJSONPath("data.total", 3).AssertJSONPath("data.uncategorized", 1).
		AssertJSONPath("data.items.0.count", 1).AssertJSONPath("data.items.4.count", 1).JSON[struct {
		Data struct {
			Items []models.AdminAttachmentCategory `json:"items"`
		} `json:"data"`
	}]().Data.Items
	image := categories[0].ID
	admin.GetJSON(fmt.Sprintf("%s&category_id=%d&images=true", library, image)).AssertOK().
		AssertJSONPath("data.total", 1).AssertJSONPath("data.items.0.owner_type", "user").AssertJSONPath("data.items.0.category_id", image)
	admin.GetJSON(library+"&category_id=0").AssertOK().AssertJSONPath("data.total", 1).AssertJSONPath("data.items.0.owner_type", "admin")
	admin.GetJSON(fmt.Sprintf("%s&category_id=%d", library, private.ID)).AssertOK().AssertJSONPath("data.total", 0)
	admin.DeleteJSON(fmt.Sprintf("/admin/attachment-categories/%d", image)).AssertOK()
	admin.GetJSON(library+"&category_id=0").AssertOK().AssertJSONPath("data.total", 2).AssertJSONPath("data.summary.uncategorized", 2)
	user.GetJSON(fmt.Sprintf("/api/attachments?all=true&category_id=%d", private.ID)).AssertOK().
		AssertJSONPath("data.total", 1).AssertJSONPath("data.items.0.category_id", private.ID)
}

func TestAttachmentSharingPermissions(t *testing.T) {
	c := inboxApp(t)
	manager, uid := signedIn(t, c, "Alice")
	grantAttachments(t, c, uid)
	file := upload(manager, "report.html", []byte("<html>example</html>"))
	path := fmt.Sprintf("/admin/attachments/%d", file.ID)
	manager.PostJSON(path+"/share", nil).AssertStatus(403)
	manager.DeleteJSON(path + "/share").AssertStatus(403)
	c.AssertDatabaseCount("admin_attachment_shares", 0)
	if _, err := model.Query[models.AdminUser]().WhereEq("id", uid).Update(c.Context(), db.Values{"super_admin": true}); err != nil {
		t.Fatal(err)
	}
	personal := personalUpload(manager, "personal.txt", []byte("personal"))
	manager.PostJSON(fmt.Sprintf("/admin/attachments/%d/share", personal.ID), nil).AssertStatus(404)
	link := manager.PostJSON(path+"/share", nil).AssertOK().JSON[struct {
		Data models.AdminAttachment `json:"data"`
	}]().Data.URL
	manager.GetJSON("/admin/attachments").AssertOK().AssertJSONPath("data.items.0.shared", true)
	c.Get(link).AssertOK().AssertDownload("report.html").AssertHeader("Content-Type", "application/octet-stream").
		AssertHeader("Cache-Control", "no-store").AssertHeader("X-Content-Type-Options", "nosniff")
	for _, invalid := range []string{"https://example.org" + link, file.URL, link + ".png"} {
		manager.PostJSON("/admin/attachments/resolve", payload{"path": invalid}).AssertStatus(404)
	}
	manager.DeleteJSON(path).AssertOK()
	c.Get(link).AssertStatus(404)
	c.AssertDatabaseCount("admin_attachment_shares", 0)
}

func TestAdminEditsUserAttachmentReferences(t *testing.T) {
	c := inboxApp(t)
	ctx := c.Context()
	manager, uid := signedIn(t, c, "Editor")
	grantAttachments(t, c, uid)
	pic := upload(manager, "cover.png", webtest.FakeImage("file", "cover.png", 16, 16).Content)
	user := c.WithToken("customer-two")
	private := user.Upload("/api/attachments", nil, webtest.FakeImage("file", "private.png", 24, 24)).AssertOK().JSON[struct {
		Data models.AdminAttachment `json:"data"`
	}]().Data
	editor := services.Owner{Type: "admin", ID: uid}
	author := services.Owner{Type: "user", ID: 2}
	if _, err := editor.SyncReferencesFor(ctx, author, "post", nil, []int64{private.ID}, true); err == nil {
		t.Fatal("admin attached a private user image")
	}
	if _, err := author.SyncReferencesFor(ctx, editor, "post", nil, []int64{private.ID}, true); err == nil {
		t.Fatal("user changed the reference owner")
	}
	refs, err := author.SyncReferences(ctx, "post", nil, []int64{private.ID}, true)
	if err != nil {
		t.Fatal(err)
	}
	edited, err := editor.SyncReferencesFor(ctx, author, "post", refs, []int64{pic.ID, refs[0], pic.ID}, true)
	if err != nil || len(edited) != 3 || edited[0] != edited[2] || edited[1] != refs[0] {
		t.Fatal(edited, err)
	}
	c.AssertDatabaseHas("admin_attachments", db.Values{"id": edited[0], "scope": "post", "owner_type": "user", "user_id": 2, "file_id": pic.FileID})
	user.GetJSON("/api/attachments").AssertOK().AssertJSONPath("data.total", 1)
	if _, err = author.SyncReferences(ctx, "post", edited[:2], nil, true); err != nil {
		t.Fatal(err)
	}
	c.AssertDatabaseCount("admin_attachments", 2)
}

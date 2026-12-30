package services_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	admin "github.com/dawnim/laravel-go-server"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

// Exercise Laravel's real S3 driver with a local HTTP endpoint. The mock checks
// the bucket, credential and object key, not a specific vendor's signature rules.
func TestCloudAttachmentDisks(t *testing.T) {
	var mu sync.Mutex
	objects := map[string][]byte{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		bucket, key, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		name := strings.TrimPrefix(bucket, "bucket-")
		if !strings.HasPrefix(key, "admin/files/") || !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=test-"+name+"/") {
			t.Errorf("incorrect path or credential for %s", r.URL.Path)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		body, exists := objects[r.URL.Path]
		switch r.Method {
		case http.MethodPut:
			if exists {
				t.Errorf("duplicate write to %s", r.URL.Path)
			}
			data, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			objects[r.URL.Path] = data
		case http.MethodHead, http.MethodGet:
			if !exists {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			if r.Method == http.MethodGet {
				_, _ = w.Write(body)
			}
		case http.MethodDelete:
			delete(objects, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()

	names := []string{"oss", "cos", "qiniu", "upyun"}
	env := map[string]string{
		"APP_ENV": "testing", "APP_DEBUG": "true", "DATABASE_URL": "sqlite::memory:", "CACHE_STORE": "memory", "SESSION_DRIVER": "memory", "QUEUE_CONNECTION": "sync", "BROADCAST_CONNECTION": "discard", "FILESYSTEM_DISK": names[0],
	}
	for _, name := range names {
		prefix := "ADMIN_" + strings.ToUpper(name) + "_"
		env[prefix+"ENDPOINT"] = server.URL
		env[prefix+"REGION"] = "test"
		env[prefix+"BUCKET"] = "bucket-" + name
		env[prefix+"ACCESS_KEY_ID"] = "test-" + name
		env[prefix+"SECRET_ACCESS_KEY"] = "test-key"
		env[prefix+"PATH_STYLE"] = "true"
	}
	c := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{admin.New()}, Drivers: []db.Driver{sqlite.Driver}}, laraveltest.Env(env), laraveltest.RefreshDatabase)
	a, alice := signedIn(t, c, "Alice")
	ctx := c.Context()
	if _, err := db.Table("admin_users").WhereEq("id", alice).Update(ctx, db.Values{"super_admin": true}); err != nil {
		t.Fatal(err)
	}
	if _, err := services.PrivateDisk(ctx, "public"); err == nil {
		t.Fatal("public disk unexpectedly allowed")
	}
	for i, name := range names {
		data := []byte("file from " + name)
		item := upload(a, name+".txt", data)
		f, err := model.Find[models.AdminFile](ctx, item.FileID)
		if err != nil || f.Disk != name {
			t.Fatalf("expected %s, got %s: %v", name, f.Disk, err)
		}
		if f.Path != "admin/files/"+item.SHA256[:2]+"/"+item.SHA256 {
			t.Fatalf("unexpected cloud object key %s", f.Path)
		}
		// Old objects must remain reachable after changing the default disk.
		config.From(ctx).Filesystems.Default = names[(i+1)%len(names)]
		a.Get(item.URL).AssertOK().AssertSee(string(data))
		a.PostJSON("/admin/attachments/preflight", payload{"files": []any{payload{"name": "again.txt", "size": len(data), "sha256": item.SHA256}}}).AssertOK().AssertJSONPath("data.items.0.name", name+".txt")
		second := upload(a, "same.txt", data)
		a.Get(second.URL).AssertOK().AssertSee(string(data))
		original, err := services.PrivateDisk(ctx, f.Disk)
		if err != nil {
			t.Fatal(err)
		}
		if err := original.Delete(ctx, f.Path); err != nil {
			t.Fatal(err)
		}
		a.PostJSON("/admin/attachments/preflight", payload{"files": []any{payload{"name": "missing.txt", "size": len(data), "sha256": item.SHA256}}}).AssertOK().AssertJSONPath("data.items.0", nil)
		a.Get(fmt.Sprintf("/admin/attachments/%d/download", item.ID)).AssertStatus(404)
		// Restore the missing object and ensure cleanup targets its original disk.
		upload(a, name+".txt", data)
		a.DeleteJSON(fmt.Sprintf("/admin/attachments/%d", item.ID)).AssertOK()
		a.DeleteJSON(fmt.Sprintf("/admin/files?ids=%d", f.ID)).AssertOK().AssertJSONPath("data.deleted", 1)
	}
	c.AssertDatabaseCount("admin_files", 0)
	mu.Lock()
	defer mu.Unlock()
	if len(objects) != 0 {
		t.Fatal("cloud objects left after cleanup", len(objects))
	}
}

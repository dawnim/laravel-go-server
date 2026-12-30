package settings_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/webtest"

	admin "github.com/dawnim/laravel-go-server"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

func TestStorageSwitchPreservesExistingFiles(t *testing.T) {
	const access, secret = "storage-access-test", "storage-secret-test"
	var mu sync.Mutex
	var object []byte
	bucket := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (!strings.HasPrefix(r.URL.Path, "/example/admin/files/") && !strings.HasPrefix(r.URL.Path, "/example/admin/probes/")) ||
			!strings.Contains(r.Header.Get("Authorization"), "Credential="+access+"/") {
			t.Errorf("unexpected object path or credential: %s", r.URL.Path)
			w.WriteHeader(403)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodDelete:
			object = nil
		case http.MethodPut:
			if object != nil {
				t.Error("duplicate write")
			}
			data, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			object = data
		case http.MethodGet, http.MethodHead:
			if object == nil {
				w.WriteHeader(404)
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(object)))
			if r.Method == http.MethodGet {
				_, _ = w.Write(object)
			}
		default:
			w.WriteHeader(405)
		}
	}))
	defer bucket.Close()
	// Laravel clones the default transport for each configured S3 client.
	original := http.DefaultTransport
	http.DefaultTransport = bucket.Client().Transport
	defer func() { http.DefaultTransport = original }()

	c := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{admin.New()}, Drivers: []db.Driver{sqlite.Driver}},
		laraveltest.Env(map[string]string{
			"APP_ENV": "testing", "DATABASE_URL": "sqlite::memory:", "FILESYSTEM_DISK": "local",
			"CACHE_STORE": "memory", "SESSION_DRIVER": "memory", "QUEUE_CONNECTION": "sync", "BROADCAST_CONNECTION": "discard",
		}), laraveltest.RefreshDatabase, laraveltest.FakeDisk("local"))
	ctx := c.Context()
	owner := models.AdminUser{Name: "Owner", Username: "owner", SuperAdmin: true, Status: 1, RoleIDs: db.NewJSON([]int64{}), PositionIDs: db.NewJSON([]int64{})}
	if err := model.Create(ctx, &owner); err != nil {
		t.Fatal(err)
	}
	token, err := services.StartSession(ctx, owner.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	client := c.WithToken(token)
	type values = map[string]any
	const path = "/admin/settings/options"
	update := func(v values) *webtest.Response {
		return client.PutJSON(path, values{"values": v})
	}
	upload := func(body string) models.AdminAttachment {
		return client.Upload("/admin/attachments", nil, webtest.File{Field: "file", Name: "test.txt", Content: []byte(body)}).AssertOK().JSON[struct {
			Data models.AdminAttachment `json:"data"`
		}]().Data
	}
	local := upload("local content")
	update(values{"storage.driver": "oss"}).AssertStatus(422)
	draft := values{
		"storage.driver": "oss", "oss.bucket": "example", "oss.endpoint": bucket.URL, "oss.region": "example",
		"oss.access_key": access, "oss.secret_key": secret, "oss.path_style": true,
	}
	const probe = "/admin/settings/test-storage"
	client.PostJSON(probe, values{"values": draft}).AssertOK().AssertJSONPath("data.disk", "admin-oss").AssertDontSee(access).AssertDontSee(secret)
	c.AssertDatabaseCount("admin_files", 1)
	c.AssertDatabaseMissing("admin_settings", db.Values{"key": "oss"})
	update(draft).AssertOK().AssertDontSee(access).AssertDontSee(secret)
	client.PostJSON(probe, values{"values": values{"oss.endpoint": "https://other.example.org"}}).AssertStatus(422)

	group, err := model.Query[models.AdminSetting]().WhereEq("key", "oss").First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if group.Val.V["bucket"] != "example" || group.Val.V["path_style"] != true {
		t.Fatal("incomplete storage configuration")
	}
	for field, want := range map[string]string{"access_key": access, "secret_key": secret} {
		if group.Val.V[field] != want {
			t.Fatalf("invalid stored %s", field)
		}
		client.GetJSON(path).AssertOK().AssertDontSee(want)
		pattern := "%" + want + "%"
		if leaked, err := db.Table("admin_operation_logs").WhereLike("before", pattern, true).OrWhereLike("after", pattern, true).Exists(ctx); err != nil || leaked {
			t.Fatalf("sensitive data in audit snapshots or query failed: %v", err)
		}
	}
	cloud := upload("cloud content")
	if local.Disk != "local" || cloud.Disk != "admin-oss" {
		t.Fatalf("unexpected disks %q, %q", local.Disk, cloud.Disk)
	}
	client.Get(local.URL).AssertOK().AssertSee("local content")
	if reused := upload("local content"); !reused.Reused || reused.ID != local.ID || reused.Disk != "local" {
		t.Fatal("old local file moved")
	}
	update(values{"storage.driver": "local"}).AssertOK()
	for _, v := range []values{{"oss.bucket": "another"}, {"oss.endpoint": "https://other.example.org"}, {"oss.region": "another"}} {
		update(v).AssertStatus(422)
	}
	if next := upload("new local content"); next.Disk != "local" {
		t.Fatal("default disk did not change back")
	}
	if reused := upload("cloud content"); !reused.Reused || reused.ID != cloud.ID || reused.Disk != "admin-oss" {
		t.Fatal("old cloud file moved")
	}
	client.Get(cloud.URL).AssertOK().AssertSee("cloud content")
	c.AssertDatabaseCount("admin_files", 3)
}

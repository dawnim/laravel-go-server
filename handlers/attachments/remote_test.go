package attachments

import (
	"bytes"
	"image"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/database/migrations"
	"github.com/dawnim/laravel-go-server/services"
)

type imageEndpoint func(*http.Request) (*http.Response, error)

func (e imageEndpoint) RoundTrip(r *http.Request) (*http.Response, error) { return e(r) }

func TestRemoteImageImport(t *testing.T) {
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	client := services.PublicClient(time.Second)
	client.Transport = imageEndpoint(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "cdn.example.org" {
			t.Fatalf("unexpected network request to %s", r.URL.Host)
		}
		response := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"image/png"}}, ContentLength: -1}
		var src io.Reader = bytes.NewReader(pngData.Bytes())
		switch r.URL.Path {
		case "/redirect":
			response.StatusCode = 302
			response.Header.Set("Location", "https://cdn.example.org/image")
		case "/oversized":
			response.ContentLength = services.DirectUploadSize + 1
		case "/stream":
			src = strings.NewReader(strings.Repeat("a", services.DirectUploadSize+1))
		case "/fake":
			src = strings.NewReader("<svg></svg>")
		case "/broken":
			src = bytes.NewReader(pngData.Bytes()[:40])
		}
		response.Body = io.NopCloser(src)
		return response, nil
	})

	c := laraveltest.New(t, laravel.Options{
		Drivers: []db.Driver{sqlite.Driver}, Migrations: migrations.All,
		Routes: laravel.Routes{API: func(route *routing.Router, _ *config.Config) {
			route.Post("/attachments/remote", func(r *web.Request) *web.Response {
				return remote(r, services.Owner{ID: 1, Type: "user"}, client)
			})
		}},
	}, laraveltest.Env(map[string]string{"APP_ENV": "testing", "DATABASE_URL": "sqlite::memory:", "CACHE_STORE": "memory", "FILESYSTEM_DISK": "local", "SESSION_DRIVER": "memory"}), laraveltest.RefreshDatabase, laraveltest.FakeDisk("local"))
	const endpoint = "/api/attachments/remote"
	for _, url := range []string{"http://localhost/path", "http://127.0.0.1", "http://[::1]", "http://192.168.1.2/f", "http://169.254.169.254", "file:///image", "https://user:password@cdn.example.org/image", "https://cdn.example.org/redirect", "https://cdn.example.org/fake", "https://cdn.example.org/broken"} {
		c.PostJSON(endpoint, RemoteInput{URL: url}).AssertStatus(422)
	}
	for _, path := range []string{"oversized", "stream"} {
		c.PostJSON(endpoint, RemoteInput{URL: "https://cdn.example.org/" + path}).AssertStatus(413)
	}
	c.AssertDatabaseCount("admin_files", 0)
	for range 2 {
		c.PostJSON(endpoint, RemoteInput{URL: "https://cdn.example.org/hello.jpg?auth=temporary"}).AssertOK().AssertJSONPath("data.name", "hello.png").AssertJSONPath("data.mime", "image/png")
	}
	c.AssertDatabaseCount("admin_files", 1).AssertDatabaseCount("admin_attachments", 1)
}

func TestPublicClientRejectsLocalSocket(t *testing.T) {
	_, err := services.PublicClient(time.Second).Get("http://127.0.0.1:1")
	if err == nil || !strings.Contains(err.Error(), "仅支持公网请求") {
		t.Fatalf("socket guard missing: %v", err)
	}
}

package services

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/database/migrations"
)

type imageEndpoint func(*http.Request) (*http.Response, error)

func (e imageEndpoint) RoundTrip(r *http.Request) (*http.Response, error) { return e(r) }

func TestRemoteImageImport(t *testing.T) {
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	client := PublicClient(time.Second)
	client.Transport = imageEndpoint(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "cdn.example.org" {
			t.Fatalf("unexpected network request to %s", r.URL.Host)
		}
		response := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"image/png"}}, ContentLength: -1}
		var src io.Reader = bytes.NewReader(pngData.Bytes())
		switch r.URL.Path {
		case "/webp":
			src = base64.NewDecoder(base64.StdEncoding, strings.NewReader("UklGRh4AAABXRUJQVlA4TBEAAAAvAUAAAAfQn/70p/+BiOh/AAA="))
		case "/redirect":
			response.StatusCode = 302
			response.Header.Set("Location", "https://cdn.example.org/image")
		case "/oversized":
			response.ContentLength = DirectUploadSize + 1
		case "/stream":
			src = strings.NewReader(strings.Repeat("a", DirectUploadSize+1))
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
	}, laraveltest.Env(map[string]string{"APP_ENV": "testing", "DATABASE_URL": "sqlite::memory:", "CACHE_STORE": "memory", "FILESYSTEM_DISK": "local", "SESSION_DRIVER": "memory"}), laraveltest.RefreshDatabase, laraveltest.FakeDisk("local"))
	owner := Owner{ID: 1, Type: "user"}
	ctx := c.Context()
	for _, url := range []string{"http://cdn.example.org/not-secure", "http://localhost/path", "http://127.0.0.1", "http://[::1]", "http://192.168.1.2/f", "http://169.254.169.254", "file:///image", "https://user:password@cdn.example.org/image", "https://cdn.example.org/redirect", "https://cdn.example.org/fake", "https://cdn.example.org/broken"} {
		if _, err := owner.importImage(ctx, url, FileInfo{}, client); web.StatusOf(err) != 422 {
			t.Fatalf("%s: %v", url, err)
		}
	}
	for _, path := range []string{"oversized", "stream"} {
		if _, err := owner.importImage(ctx, "https://cdn.example.org/"+path, FileInfo{}, client); web.StatusOf(err) != 413 {
			t.Fatalf("%s: %v", path, err)
		}
	}
	c.AssertDatabaseCount("admin_files", 0)
	for _, path := range []string{"hello.jpg?auth=temporary", "same"} {
		item, err := owner.importImage(ctx, "https://cdn.example.org/"+path, FileInfo{}, client)
		if err != nil || item.Name != "hello.png" || item.Mime != "image/png" {
			t.Fatalf("import %s: %+v %v", path, item, err)
		}
	}
	c.AssertDatabaseCount("admin_files", 1).AssertDatabaseCount("admin_attachments", 1)
	webp, err := owner.importImage(ctx, "https://cdn.example.org/webp", FileInfo{}, client)
	if err != nil || webp.Mime != "image/webp" || webp.Name != "webp.webp" {
		t.Fatalf("webp: %+v %v", webp, err)
	}
}

func TestPublicClientRejectsLocalSocket(t *testing.T) {
	_, err := PublicClient(time.Second).Get("http://127.0.0.1:1")
	if err == nil || !strings.Contains(err.Error(), "仅支持公网请求") {
		t.Fatalf("socket guard missing: %v", err)
	}
}

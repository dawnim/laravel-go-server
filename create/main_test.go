package main

import (
	"archive/zip"
	"bytes"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestReleaseSelection(t *testing.T) {
	mux := http.NewServeMux()
	mux.Handle("/latest/download/admin.zip", http.RedirectHandler("/download/v2.0.0/admin.zip", http.StatusFound))
	mux.HandleFunc("/download/v2.0.0/admin.zip", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "latest") })
	mux.HandleFunc("/download/v1.0.0/bbs.zip", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "pinned") })
	server := httptest.NewServer(mux)
	defer server.Close()
	original := releaseURL
	defer func() { releaseURL = original }()
	releaseURL = server.URL

	for _, tc := range []struct{ template, version, want string }{
		{"admin", "", "latest"},
		{"bbs", "v1.0.0", "pinned"},
	} {
		data, err := archive("", tc.template, tc.version)
		if err != nil || string(data) != tc.want {
			t.Fatalf("%s %s = %q, %v", tc.template, tc.version, data, err)
		}
	}
	if _, err := archive("", "admin", "v1.0.0"); err == nil {
		t.Fatal("missing asset fell back to latest")
	}
}

func TestInvalidVersion(t *testing.T) {
	for _, args := range [][]string{
		{"--version=main"}, {"--version=v1.2.3-rc.1"},
		{"--version=v1.2.3", "--local"}, {"--version=v1.2.3", "--source=."},
	} {
		if err := create(append([]string{filepath.Join(t.TempDir(), "app")}, args...)); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}

func TestExtract(t *testing.T) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	if err := w.AddFS(fstest.MapFS{
		"package-lock.json":      {},
		"pnpm-lock.yaml":         {},
		"mobile/android/gradlew": {Mode: 0755},
	}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	for _, pm := range []string{"npm", "pnpm"} {
		dir := t.TempDir()
		if err := extract(buf.Bytes(), dir, pm); err != nil {
			t.Fatal(err)
		}
		files := os.DirFS(dir)
		for name, owner := range map[string]string{"package-lock.json": "npm", "pnpm-lock.yaml": "pnpm"} {
			if _, err := fs.Stat(files, name); (err == nil) != (pm == owner) {
				t.Errorf("%s: unexpected lockfile selection for %s", pm, name)
			}
		}
		if info, err := fs.Stat(files, "mobile/android/gradlew"); err != nil || info.Mode()&0111 == 0 {
			t.Errorf("%s: missing executable gradlew", pm)
		}
	}
}

func TestRejectInvalidArchive(t *testing.T) {
	if extract([]byte("not a zip"), t.TempDir(), "npm") == nil {
		t.Fatal("accepted invalid ZIP")
	}
	for name, mode := range map[string]fs.FileMode{"../outside": 0644, `..\outside`: 0644, "link": fs.ModeSymlink} {
		var buf bytes.Buffer
		w := zip.NewWriter(&buf)
		h := &zip.FileHeader{Name: name}
		h.SetMode(mode)
		if _, err := w.CreateHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Create("pnpm-lock.yaml"); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if err := extract(buf.Bytes(), t.TempDir(), "npm"); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
}

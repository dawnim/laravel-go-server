package commands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
)

func TestRenameProject(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GOWORK", "off")
	c := laraveltest.New(t, laravel.Options{
		Env:      config.NewEnv(map[string]string{"APP_ENV": "local"}),
		Commands: []laravel.Command{&Rename{}},
	})
	files := map[string]string{
		"go.mod": "module app\n\ngo 1.27.0\n",
		"routes/api.go": `package routes

import (
	"app-extra/models"
	users "app/models"
)

const label = "app/models"
`,
		".env.example": "APP_NAME=LaravelSimple\r\nCACHE_PREFIX=laravel_simple_local_\r\nREVERB_APP_ID=laravel-simple\r\nREVERB_SCALING_CHANNEL=laravel_simple:local:reverb\r\n",
		".env":         "APP_NAME=LaravelSimple\nCACHE_PREFIX=custom_\nDATABASE_URL=sqlite:laravel_simple.db\nAPP_KEY=laravel-simple-key\n",
		"package.json": `{"name": "laravel-simple"}`,
		"package-lock.json": `{
  "name": "laravel-simple",
  "lockfileVersion": 3,
  "packages": {
    "": {"name": "laravel-simple"}
  }
}`,
		"deploy/laravel-app.service": "[Unit]\nDescription=Laravel Simple\n",
		"node_modules/demo/main.go":  "package demo\nimport \"app/models\"\n",
	}
	for file, body := range files {
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func() {
		t.Helper()
		for file, want := range files {
			if got, err := os.ReadFile(file); err != nil || string(got) != want {
				t.Errorf("%s: got %q, want %q (%v)", file, got, want, err)
			}
		}
	}
	c.Command("admin:rename ../bad").AssertFailed()
	check()
	// 模板的 Go 模块本来就叫 app，项目名仍然需要同步。
	c.Command("admin:rename app").AssertSuccessful()
	for file, want := range map[string]string{
		"package.json": `"name": "app"`, "package-lock.json": `"name": "app"`,
		".env": "APP_NAME=app", ".env.example": "CACHE_PREFIX=app_local_",
		"deploy/laravel-app.service": "Description=app",
	} {
		body, err := os.ReadFile(file)
		if err != nil || !strings.Contains(string(body), want) {
			t.Fatalf("%s 未同步项目名: %s (%v)", file, body, err)
		}
	}
	files["go.mod"] = "module example.com/my-app\n\ngo 1.27.0\n"
	files["routes/api.go"] = strings.Replace(files["routes/api.go"], `"app/models"`, `"example.com/my-app/models"`, 1)
	files[".env.example"] = "APP_NAME=my-app\r\nCACHE_PREFIX=my_app_local_\r\nREVERB_APP_ID=my-app\r\nREVERB_SCALING_CHANNEL=my_app:local:reverb\r\n"
	files[".env"] = strings.Replace(files[".env"], "LaravelSimple", "my-app", 1)
	for _, file := range []string{"package.json", "package-lock.json"} {
		files[file] = strings.ReplaceAll(files[file], "laravel-simple", "my-app")
	}
	files["deploy/laravel-app.service"] = "[Unit]\nDescription=my-app\n"
	for range 2 {
		c.Command("admin:rename example.com/my-app").AssertSuccessful()
		check()
	}
}

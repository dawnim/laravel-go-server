package commands

import (
	"os"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/process"
	"go.laravel.com/processtest"
)

func TestInstall(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	const dsn = "sqlite:storage/test.sqlite"
	t.Setenv("DATABASE_URL", dsn)
	t.Setenv("ADMIN_PASSWORD", "test-password")
	for _, name := range []string{"APP_KEY", "REVERB_APP_KEY", "REVERB_APP_SECRET"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	if err := os.WriteFile(".env.example", []byte("APP_KEY=\nDATABASE_URL=sqlite:initial\nAPP_NAME=demo\n"), 0600); err != nil {
		t.Fatal(err)
	}
	client := laraveltest.New(t, laravel.Options{
		Env:      config.NewEnv(map[string]string{"APP_BASE_PATH": dir}),
		Commands: []laravel.Command{&Install{}},
	})
	processes := processtest.New(client)
	client.Command("admin:install --pm=invalid").AssertFailed()
	client.Command("admin:install --database=mysql").AssertFailed()
	client.Command("admin:install --pm=pnpm --no-dev").AssertSuccessful()
	processes.AssertRanWhere(func(cmd *process.Command) bool {
		return len(cmd.Args) == 3 && cmd.Args[0] == "migrate" && cmd.Args[2] == "--seeder=admin:defaults" && cmd.Env["ADMIN_PASSWORD"] == "test-password"
	})
	processes.AssertRan("pnpm install --frozen-lockfile")
	data, err := os.ReadFile(".env")
	if err != nil || !strings.Contains(string(data), "APP_KEY=base64:") || !strings.Contains(string(data), "DATABASE_URL="+dsn) || strings.Contains(string(data), "test-password") {
		t.Fatalf("invalid environment: %v", err)
	}
	client.Command("admin:install --skip-frontend").AssertSuccessful()
	again, err := os.ReadFile(".env")
	if err != nil || string(data) != string(again) {
		t.Fatal("repeat install changed environment")
	}
}

func TestInstallRejectsUnrelatedDatabase(t *testing.T) {
	t.Chdir(t.TempDir())
	const dsn = "sqlite:test.sqlite"
	conn, err := db.Open(db.Config{URL: dsn}, sqlite.Driver)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx := t.Context()
	if _, err := conn.ExecContext(ctx, "create table orders(id integer)"); err != nil {
		t.Fatal(err)
	}
	if _, err := installedAdmin(ctx, dsn); err == nil {
		t.Fatal("unrelated database accepted")
	}
	if _, err := conn.ExecContext(ctx, "create table admin_users(super_admin integer)"); err != nil {
		t.Fatal(err)
	}
	if _, err := installedAdmin(ctx, dsn); err == nil {
		t.Fatal("unrelated account table accepted")
	}
	if _, err := conn.ExecContext(ctx, "create table migrations(id integer)"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, "insert into admin_users values (1)"); err != nil {
		t.Fatal(err)
	}
	if installed, err := installedAdmin(ctx, dsn); err != nil || !installed {
		t.Fatalf("admin not detected: %v", err)
	}
}

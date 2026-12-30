package commands

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/process"

	"github.com/dawnim/laravel-go-server/models"
)

type Install struct {
	database, pm        string
	skipFrontend, noDev bool
}

func (*Install) Name() string        { return "admin:install" }
func (*Install) Description() string { return "初始化环境、迁移数据库并安装前端依赖" }

func (i *Install) Flags(flags *flag.FlagSet) {
	flags.StringVar(&i.database, "database", "", "sqlite（默认）、mariadb、mysql 或 postgres")
	flags.StringVar(&i.pm, "pm", "", "npm 或 pnpm（默认根据锁文件选择）")
	flags.BoolVar(&i.skipFrontend, "skip-frontend", false, "只初始化服务端")
	flags.BoolVar(&i.noDev, "no-dev", false, "安装后不启动开发服务")
}

func (i *Install) Run(ctx context.Context, c *console.Console) error {
	if i.pm == "" {
		i.pm = "npm"
		if _, err := os.Stat("package-lock.json"); errors.Is(err, fs.ErrNotExist) {
			i.pm = "pnpm"
		}
	}
	if i.pm != "npm" && i.pm != "pnpm" {
		return errors.New("请选择 npm 或 pnpm")
	}
	env := config.ReadEnv(".")
	dsn := env.String("DATABASE_URL")
	if dsn == "" {
		dsn = "sqlite:storage/database.sqlite"
		if i.database != "" && i.database != "sqlite" {
			if c.Input == nil {
				return errors.New("请通过 DATABASE_URL 配置数据库连接")
			}
			var err error
			dsn, err = c.Secret(ctx, "数据库连接 URL")
			if err != nil {
				return err
			}
		}
	}
	u, err := url.Parse(dsn)
	if err != nil || !slices.Contains([]string{"sqlite", "mariadb", "mysql", "postgres"}, u.Scheme) {
		return errors.New("数据库连接 URL 无效")
	}
	if i.database != "" && i.database != u.Scheme {
		return errors.New("指定数据库与 DATABASE_URL 不符")
	}
	if err := os.MkdirAll("storage", 0755); err != nil {
		return err
	}
	installed, err := installedAdmin(ctx, dsn)
	if err != nil {
		return err
	}

	password := env.String("ADMIN_PASSWORD")
	generated := false
	if !installed && password == "" {
		if c.Input != nil {
			password, err = c.Secret(ctx, "管理员密码，留空自动生成")
			if err != nil {
				return err
			}
		}
		if password == "" {
			password, generated = rand.Text(), true
		}
	}
	if !installed && !models.ValidAdminPassword(password) {
		return errors.New("管理员密码至少 6 个字符，最多 72 字节")
	}

	body, err := os.ReadFile(".env")
	fresh := errors.Is(err, fs.ErrNotExist)
	if fresh {
		body, err = os.ReadFile(".env.example")
	}
	if err != nil {
		return err
	}
	values := map[string]string{}
	if fresh || env.String("DATABASE_URL") == "" {
		values["DATABASE_URL"] = dsn
	}
	for key, value := range map[string]string{
		"APP_KEY":           crypt.GenerateKey(config.From(ctx).App.Cipher),
		"REVERB_APP_KEY":    rand.Text(),
		"REVERB_APP_SECRET": rand.Text(),
	} {
		if env.String(key) == "" {
			values[key] = value
		}
	}
	if len(values) > 0 {
		if err := os.WriteFile(".env", installEnv(string(body), values), 0600); err != nil {
			return err
		}
	}

	// Start a fresh Laravel process to load the new environment.
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	runner := process.Timeout(0).EnsureSuccessful().Quietly().Stdout(c.Stdout()).Stderr(c.Stderr())
	if _, err := runner.Env("ADMIN_PASSWORD", password).Run(ctx, exe, "migrate", "--force", "--seeder=admin:defaults"); err != nil {
		return err
	}
	if generated {
		c.Linef("管理员 %s · 初始密码 %s", env.String("ADMIN_USERNAME", "admin"), password)
	}
	if i.skipFrontend {
		return nil
	}
	args := []string{"ci"}
	if i.pm == "pnpm" {
		args = []string{"install", "--frozen-lockfile"}
	}
	runner = runner.UnsetEnv("ADMIN_PASSWORD")
	if _, err := runner.Run(ctx, i.pm, args...); err != nil || i.noDev {
		return err
	}
	// Keep Air and Vite in the terminal group so Ctrl+C reaches both.
	dev := exec.Command(i.pm, "run", "dev")
	dev.Env = append(os.Environ(), "ADMIN_PASSWORD=")
	dev.Stdin, dev.Stdout, dev.Stderr = os.Stdin, c.Stdout(), c.Stderr()
	return dev.Run()
}

func installedAdmin(ctx context.Context, dsn string) (bool, error) {
	conn, err := db.Open(db.Config{URL: dsn}, mysql.Driver, postgres.Driver, sqlite.Driver)
	if err != nil {
		return false, err
	}
	defer conn.Close()
	tables, err := conn.Schema().Tables(ctx)
	if db.FailureOf(err) == db.MissingDatabase {
		return false, nil
	}
	if err != nil || len(tables) == 0 {
		return false, err
	}
	var migrations, admins bool
	for _, table := range tables {
		switch table.Name {
		case "migrations":
			migrations = true
		case "admin_users":
			admins = true
		}
	}
	if !migrations || !admins {
		return false, errors.New("数据库非空，请使用空库安装")
	}
	return db.Table("admin_users").On(conn).WhereEq("super_admin", true).Exists(ctx)
}

func installEnv(body string, values map[string]string) []byte {
	lines := strings.Split(strings.TrimRight(body, "\r\n"), "\n")
	for i, line := range lines {
		name, _, _ := strings.Cut(line, "=")
		key := strings.TrimSpace(name)
		if v, ok := values[key]; ok {
			lines[i] = key + "=" + v
			delete(values, key)
		}
	}
	for k, v := range values {
		lines = append(lines, k+"="+v)
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

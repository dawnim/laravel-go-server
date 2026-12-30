// Command create builds an application from a Laravel Simple release or local checkout.
package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var releaseURL = "https://github.com/dawnim/laravel-simple/releases"

func main() {
	if err := create(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func create(args []string) error {
	flags := flag.NewFlagSet("create", flag.ExitOnError)
	version := flags.String("version", "", "Simple 正式版标签（如 v1.2.3），默认使用最新正式版")
	source := flags.String("source", "", "使用本地 laravel-simple Git 工作目录")
	template := flags.String("template", "admin", "admin 纯后台或 bbs 社区")
	module := flags.String("module", "", "Go 模块路径，默认使用目录名")
	pm := flags.String("pm", "npm", "npm 或 pnpm")
	database := flags.String("database", "", "sqlite（默认）、mariadb、mysql 或 postgres")
	local := flags.Bool("local", false, "使用本地模板（默认 ../laravel-simple）及其同级的两个扩展")
	noInstall := flags.Bool("no-install", false, "只创建项目")
	noDev := flags.Bool("no-dev", false, "安装后不启动开发服务")
	flags.Usage = func() {
		fmt.Fprintln(os.Stderr, "用法: create 项目目录 [选项]")
		flags.PrintDefaults()
	}
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		args = append(args[1:], args[0])
	}
	flags.Parse(args)
	if flags.NArg() != 1 || (*template != "admin" && *template != "bbs") || (*pm != "npm" && *pm != "pnpm") {
		return errors.New("用法: create 项目目录 --template=admin|bbs --pm=npm|pnpm")
	}
	if *version != "" {
		if *local || *source != "" {
			return errors.New("--version 不能与 --source 或 --local 同时使用")
		}
		if ok, _ := regexp.MatchString(`^v[0-9]+\.[0-9]+\.[0-9]+$`, *version); !ok {
			return errors.New("--version 请使用正式版标签，如 v1.2.3")
		}
	}
	dest, err := filepath.Abs(flags.Arg(0))
	if err != nil {
		return err
	}
	if *module == "" {
		*module = filepath.Base(dest)
	}
	if _, err := os.Lstat(dest); !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("请使用新的目录 %s", dest)
	}
	if *local && *source == "" {
		*source = "../laravel-simple"
	}
	stage, err := os.MkdirTemp(filepath.Dir(dest), ".tealisle-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	data, err := archive(*source, *template, *version)
	if err != nil {
		return err
	}
	if err := extract(data, stage, *pm); err != nil {
		return err
	}
	if *local {
		if err := extensions(filepath.Join(*source, ".."), stage, *pm); err != nil {
			return err
		}
	}
	if err := run(stage, "go", "mod", "tidy"); err != nil {
		return err
	}
	if err := run(stage, "go", "run", ".", "admin:rename", *module); err != nil {
		return err
	}
	if err := os.Rename(stage, dest); err != nil {
		return err
	}
	fmt.Println("项目已创建", dest)
	if *noInstall {
		return nil
	}
	install := []string{"run", ".", "admin:install", "--pm=" + *pm, "--database=" + *database}
	if *noDev {
		install = append(install, "--no-dev")
	}
	return run(dest, "go", install...)
}

func run(dir, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

func archive(source, template, version string) ([]byte, error) {
	if source != "" {
		cmd := exec.Command("go", "run", "./scripts/templates", template)
		cmd.Dir, cmd.Stderr = source, os.Stderr
		cmd.Env = append(os.Environ(), "GOWORK=off")
		return cmd.Output()
	}

	path := "latest/download"
	if version != "" {
		path = "download/" + version
	}
	url := releaseURL + "/" + path + "/" + template + ".zip"
	fmt.Println("下载模板", url)
	client := http.Client{Timeout: 2 * time.Minute}
	resp, err := client.Get(url)
	if err != nil {
		return nil, fmt.Errorf("下载模板失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载模板失败（%s），请确认该版本已发布 %s.zip，或使用 --source 指定本地源码", resp.Status, template)
	}
	const limit = 64 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if len(data) > limit {
		return nil, errors.New("模板 ZIP 超过 64 MiB")
	}
	return data, err
}

func extract(data []byte, dest, pm string) error {
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return fmt.Errorf("无法读取模板 ZIP: %w", err)
	}
	remaining := uint64(128 << 20)
	for _, f := range r.File {
		name := strings.TrimSuffix(f.Name, "/")
		if !fs.ValidPath(name) || strings.ContainsAny(name, `\:`) || f.Mode().Type()&^fs.ModeDir != 0 {
			return fmt.Errorf("无效的模板文件: %s", f.Name)
		}
		if f.UncompressedSize64 > remaining {
			return errors.New("模板解压后超过 128 MiB")
		}
		remaining -= f.UncompressedSize64
	}
	if err := os.CopyFS(dest, r); err != nil {
		return err
	}
	unused := "pnpm-lock.yaml"
	if pm == "pnpm" {
		unused = "package-lock.json"
	}
	return os.Remove(filepath.Join(dest, unused))
}

func extensions(base, dest, pm string) error {
	server, admin := filepath.Join(base, "laravel-go-server"), filepath.Join(base, "laravel-admin")
	local := filepath.Join(dest, ".tealisle")
	if _, err := os.Stat(filepath.Join(admin, "dist/index.js")); err != nil {
		return errors.New("请先在 laravel-admin 构建前端扩展")
	}
	for _, dir := range []string{"commands", "database", "events", "handlers", "internal", "jobs", "models", "notifications", "resources", "routes", "services", "support"} {
		if err := os.CopyFS(filepath.Join(local, "server", dir), os.DirFS(filepath.Join(server, dir))); err != nil {
			return err
		}
	}
	for _, file := range []string{"go.mod", "go.sum", "admin.go"} {
		data, err := os.ReadFile(filepath.Join(server, file))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(local, "server", file), data, 0644); err != nil {
			return err
		}
	}
	if err := run(dest, "go", "mod", "edit", "-replace=github.com/dawnim/laravel-go-server=./.tealisle/server"); err != nil {
		return err
	}
	if err := run(admin, "npm", "pack", "--silent", "--ignore-scripts", "--pack-destination", local); err != nil {
		return err
	}
	files, err := filepath.Glob(filepath.Join(local, "*.tgz"))
	if err != nil || len(files) != 1 {
		return errors.New("前端扩展打包失败")
	}
	if err := run(dest, "npm", "pkg", "set", "dependencies.@dawnim/laravel-admin=file:.tealisle/"+filepath.Base(files[0])); err != nil {
		return err
	}
	if pm == "pnpm" {
		return run(dest, "pnpm", "install", "--lockfile-only", "--ignore-scripts")
	}
	return run(dest, "npm", "install", "--package-lock-only", "--ignore-scripts", "--no-audit", "--no-fund")
}

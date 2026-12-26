// Package schema compares an application's migrations with the live schema.
package schema

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
)

type Source struct {
	Directory  string
	File       string
	Connection config.Connection
	Drivers    []db.Driver
	Migrations []db.Migration
	Dump       *db.SchemaDump
	Embedded   fs.FS
}

func Application(ctx context.Context, options laravel.Options, name string) (Source, error) {
	cfg := config.From(ctx)
	conn := cfg.Database.Connection
	if name != "" {
		var ok bool
		if conn, ok = cfg.Database.Connections[name]; !ok {
			return Source{}, fmt.Errorf("未知数据库连接 %q", name)
		}
	} else {
		name = cmp.Or(cfg.Database.Default, "default")
	}

	migrations, err := laravel.Migrations(options)
	if err != nil {
		return Source{}, err
	}
	dir := filepath.Join(cfg.App.BasePath, "database", "schema")
	source := Source{
		Directory: dir, Connection: conn, Drivers: options.Drivers,
		Migrations: migrations, Embedded: options.Schema,
		File: fmt.Sprintf("%s-%s.json", name, db.From(ctx).Dialect()),
	}
	if filepath.Base(source.File) != source.File {
		return Source{}, errors.New("数据库连接名不能包含路径")
	}
	for _, extension := range []string{".dump", ".sql"} {
		file := name + "-schema" + extension
		data, err := source.read(file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return Source{}, err
		}
		source.Dump = &db.SchemaDump{Path: filepath.Join(dir, file), Contents: data}
		break
	}

	return source, nil
}

func (s Source) read(file string) ([]byte, error) {
	if s.Embedded != nil {
		data, err := fs.ReadFile(s.Embedded, file)
		if !errors.Is(err, fs.ErrNotExist) {
			return data, err
		}
	}

	return os.ReadFile(filepath.Join(s.Directory, file))
}

type Snapshot struct {
	Version    int              `json:"version"`
	Dialect    string           `json:"dialect"`
	Migrations []string         `json:"migrations"`
	Tables     map[string]Table `json:"tables"`
	Checksum   string           `json:"checksum"`
}

func (s Source) Save(ctx context.Context) error {
	target, err := s.build(ctx)
	if err != nil {
		return err
	}
	if len(target.Tables) == 0 {
		return errors.New("迁移没有生成业务表，无法创建目标快照")
	}
	target.Checksum, err = s.checksum(target)
	if err != nil {
		return err
	}
	data, err := json.Marshal(target, json.Deterministic(true), jsontext.WithIndent("  "))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Directory, 0755); err != nil {
		return err
	}

	return os.WriteFile(filepath.Join(s.Directory, s.File), append(data, '\n'), 0644)
}

func (s Source) Load(ctx context.Context) (Snapshot, error) {
	// A local snapshot command can have written a newer file than this binary.
	var data []byte
	var err error
	production := config.From(ctx).App.Env == config.Production
	if !production {
		data, err = os.ReadFile(filepath.Join(s.Directory, s.File))
	}
	if production || errors.Is(err, fs.ErrNotExist) {
		data, err = s.read(s.File)
	}
	if err != nil {
		return Snapshot{}, fmt.Errorf("未能读取 %s，请先在开发环境运行 admin:schema snapshot: %w", s.File, err)
	}
	var target Snapshot
	if err := json.Unmarshal(data, &target, json.RejectUnknownMembers(true)); err != nil {
		return Snapshot{}, err
	}
	sum, err := s.checksum(target)
	if err != nil {
		return Snapshot{}, err
	}
	if target.Version != 1 || len(target.Tables) == 0 || target.Dialect != db.From(ctx).Dialect().String() || target.Checksum != sum {
		return Snapshot{}, errors.New("快照不完整或与当前迁移、方言不一致，请重新生成")
	}

	return target, nil
}

func (s Source) checksum(snapshot Snapshot) (string, error) {
	snapshot.Checksum = ""
	state, err := json.Marshal(snapshot, json.Deterministic(true))
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	hash.Write(state)
	if s.Dump != nil {
		hash.Write(s.Dump.Contents)
	}
	var names []string
	for _, migration := range s.Migrations {
		names = append(names, migration.Name)
	}
	slices.Sort(names)
	for _, name := range names {
		fmt.Fprintln(hash, name)
	}

	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

func (s Source) build(ctx context.Context) (target Snapshot, err error) {
	err = s.WithTemporaryDatabase(ctx, ":memory:", func(scoped context.Context, _ string) error {
		migrator := db.Migrator{DB: db.From(scoped), Migrations: s.Migrations, Schema: s.Dump}
		if _, err := migrator.Migrate(scoped); err != nil {
			return err
		}
		var inspectErr error
		target, inspectErr = Inspect(scoped)
		return inspectErr
	})
	return target, err
}

// WithTemporaryDatabase 用独立连接运行快照或旧备份升级，结束后清理临时库。
func (s Source) WithTemporaryDatabase(ctx context.Context, sqlitePath string, run func(context.Context, string) error) (err error) {
	dialect := db.From(ctx).Dialect()
	name := sqlitePath
	conn := db.Config{URL: "sqlite:" + sqlitePath, TimePrecision: s.Connection.TimePrecision}
	if dialect != db.SQLite {
		host, parseErr := url.Parse(cmp.Or(s.Connection.WriteURL, s.Connection.URL))
		if parseErr != nil {
			return errors.New("无效的数据库连接地址")
		}
		name = "admin_schema_" + strings.ToLower(rand.Text())
		create := "CREATE DATABASE " + dialect.Quote(name)
		if dialect == db.MySQL || dialect == db.MariaDB {
			collation, err := db.SelectOne[string](ctx, "SELECT @@collation_database")
			if err != nil {
				return err
			}
			create += " COLLATE " + dialect.Quote(collation)
		}
		if _, err := db.Exec(ctx, create); err != nil {
			return fmt.Errorf("无法建立临时结构库: %w", err)
		}
		defer func() {
			_, cleanup := db.Exec(context.WithoutCancel(ctx), "DROP DATABASE "+dialect.Quote(name))
			err = errors.Join(err, cleanup)
		}()

		host.Path, host.RawPath = "/"+name, ""
		conn.URL, conn.Password = host.String(), s.Connection.Password
	}

	isolated, err := db.Open(conn, s.Drivers...)
	if err != nil {
		return err
	}
	defer isolated.Close()
	return run(isolated.Context(ctx), name)
}

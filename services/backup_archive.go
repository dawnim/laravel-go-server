package services

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/storage"

	"github.com/dawnim/laravel-go-server/database/schema"
)

func (t backupTarget) command(ctx context.Context, restore bool, dir string) (*exec.Cmd, error) {
	var tool string
	var args, env []string
	u := t.url
	password, _ := u.User.Password()
	switch t.dialect {
	case db.SQLite:
		tool = "sqlite3"
		args = []string{"-batch", "-bail", "-init", os.DevNull, t.name, ".backup database"}
		if restore {
			args[len(args)-1] = ".restore database"
		}
	case db.MySQL, db.MariaDB:
		tool = "mysql"
		if t.dialect == db.MariaDB {
			tool = "mariadb"
		}
		args = []string{"--no-defaults", "--protocol=TCP", "--host=" + u.Hostname(), "--user=" + u.User.Username()}
		if u.Port() != "" {
			args = append(args, "--port="+u.Port())
		}
		if restore {
			args = append(args, "--binary-mode")
		} else {
			if tool == "mysql" {
				tool = "mysqldump"
			} else {
				tool = "mariadb-dump"
			}
			args = append(args, "--single-transaction", "--quick", "--hex-blob", "--triggers", "--routines", "--events", "--skip-comments")
		}
		args = append(args, t.name)
		env = append(env, "MYSQL_PWD="+password)
	case db.Postgres:
		tool = "pg_dump"
		args = []string{"--host=" + u.Hostname(), "--username=" + u.User.Username(), "--no-password", "--no-owner", "--no-privileges"}
		if u.Port() != "" {
			args = append(args, "--port="+u.Port())
		}
		if restore {
			tool = "pg_restore"
			args = append(args, "--clean", "--if-exists", "--single-transaction", "--dbname="+t.name, "database")
		} else {
			args = append(args, "--format=custom", "--dbname="+t.name)
		}
		env = append(env, "PGPASSWORD="+password)
		if ssl := u.Query().Get("sslmode"); ssl != "" {
			env = append(env, "PGSSLMODE="+ssl)
		}
	}
	if _, err := exec.LookPath(tool); err != nil {
		return nil, fmt.Errorf("找不到数据库工具 %s", tool)
	}
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Dir = dir
	cmd.Env = append(env, "PATH="+os.Getenv("PATH"), "LC_ALL=C")
	return cmd, nil
}

func (b *Manifest) inspect(t backupTarget) error {
	ctx := t.ctx
	var err error
	if t.application != nil {
		b.Migrations, err = db.Table("migrations").OrderBy("migration").Pluck[string](ctx, "migration")
		if err != nil {
			return err
		}
	}
	switch t.dialect {
	case db.SQLite:
		b.Objects = "表、索引、视图、触发器"
		b.DatabaseVersion, err = db.SelectOne[string](ctx, "SELECT sqlite_version()")
	case db.MySQL, db.MariaDB:
		b.Objects = "表、索引、视图、触发器、例程、事件"
		current, err := db.SelectOne[string](ctx, "SELECT DATABASE()")
		if err != nil {
			return err
		}
		if current != t.name {
			return errors.New("连接目标与当前数据库名不一致")
		}
		n, err := db.SelectOne[int](ctx, "SELECT count(*) FROM information_schema.tables WHERE table_schema=database() AND table_type='BASE TABLE' AND engine<>'InnoDB'")
		if err != nil {
			return err
		}
		if n > 0 {
			return errors.New("存在非 InnoDB 表，无法执行一致性备份")
		}
		b.DatabaseVersion, err = db.SelectOne[string](ctx, "SELECT VERSION()")
		return err
	case db.Postgres:
		b.Objects = "表、索引、序列、视图、触发器、例程"
		current, err := db.SelectOne[string](ctx, "SELECT current_database()")
		if err != nil {
			return err
		}
		if current != t.name || strings.Contains(t.name, "=") {
			return errors.New("连接目标与当前数据库名不一致")
		}
		b.DatabaseVersion, err = db.SelectOne[string](ctx, "SHOW server_version")
		return err
	}
	return err
}

func (t backupTarget) export(ctx context.Context, dir string) error {
	cmd, err := t.command(ctx, false, dir)
	if err != nil {
		return err
	}
	if t.dialect != db.SQLite {
		file, err := os.OpenFile(filepath.Join(dir, "database"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
		if err != nil {
			return err
		}
		cmd.Stdout = file
		defer file.Close()
	}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s 导出失败，请检查客户端版本及权限: %w", filepath.Base(cmd.Path), err)
	}
	return nil
}

func (b *Manifest) dump(ctx context.Context, t backupTarget) error {
	if err := b.inspect(t); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "admin-backup-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := t.export(ctx, dir); err != nil {
		return err
	}
	source, err := os.Open(filepath.Join(dir, "database"))
	if err != nil {
		return err
	}
	defer source.Close()
	archive, err := os.OpenFile(filepath.Join(dir, "archive"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer archive.Close()
	digest := sha256.New()
	if err := seal(ctx, source, io.MultiWriter(archive, digest)); err != nil {
		return err
	}
	b.Checksum = fmt.Sprintf("%x", digest.Sum(nil))
	if b.Size, err = archive.Seek(0, io.SeekCurrent); err != nil {
		return err
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return err
	}
	disk := storage.From(ctx).Disk(b.Disk)
	file := backupRoot(ctx) + "archives/" + b.ID + ".enc"
	if err := disk.WriteStream(ctx, file, archive); err != nil {
		return err
	}
	return b.verify(ctx, io.Discard)
}

// Bound memory even for large exports. The encrypted manifest authenticates
// the size and SHA-256 of the complete sequence, including block order.
func seal(ctx context.Context, src io.Reader, dst io.Writer) error {
	compressed, writer := io.Pipe()
	defer compressed.Close()
	go func() {
		gz := gzip.NewWriter(writer)
		n, err := io.Copy(gz, src)
		if n == 0 && err == nil {
			err = errors.New("导出文件为空")
		}
		writer.CloseWithError(errors.Join(err, gz.Close()))
	}()
	block := make([]byte, 1<<20)
	for {
		n, err := io.ReadFull(compressed, block)
		if err == io.EOF {
			return nil
		}
		if err != nil && err != io.ErrUnexpectedEOF {
			return err
		}
		value, err := crypt.EncryptString(ctx, string(block[:n]))
		if err != nil {
			return err
		}
		if _, err := io.WriteString(dst, value+"\n"); err != nil {
			return err
		}
	}
}

func (b Manifest) verify(ctx context.Context, dst io.Writer) error {
	disk, err := backupDisk(ctx, b.Disk)
	if err != nil {
		return err
	}
	stream, err := disk.ReadStream(ctx, backupRoot(ctx)+"archives/"+b.ID+".enc")
	if err != nil {
		return err
	}
	defer stream.Close()
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(digest, dst), stream)
	if err != nil {
		return err
	}
	if n != b.Size || fmt.Sprintf("%x", digest.Sum(nil)) != b.Checksum {
		return errors.New("备份文件校验失败，未执行恢复")
	}
	return nil
}

func (b Manifest) unpack(ctx context.Context, dir string) error {
	archive, err := os.OpenFile(filepath.Join(dir, "archive"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer archive.Close()
	if err := b.verify(ctx, archive); err != nil {
		return err
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return err
	}
	compressed, writer := io.Pipe()
	defer compressed.Close()
	go func() {
		scanner := bufio.NewScanner(archive)
		scanner.Buffer(nil, 4<<20)
		for scanner.Scan() {
			block, err := crypt.DecryptString(ctx, scanner.Text())
			if err != nil {
				writer.CloseWithError(err)
				return
			}
			if _, err := io.WriteString(writer, block); err != nil {
				return
			}
		}
		writer.CloseWithError(scanner.Err())
	}()
	reader, err := gzip.NewReader(compressed)
	if err != nil {
		return err
	}
	defer reader.Close()
	dump, err := os.OpenFile(filepath.Join(dir, "database"), os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(dump, reader)
	return errors.Join(err, dump.Close())
}

func (t backupTarget) importDump(ctx context.Context, dir string) error {
	cmd, err := t.command(ctx, true, dir)
	if err != nil {
		return err
	}
	if t.dialect == db.MariaDB || t.dialect == db.MySQL {
		file, err := os.Open(filepath.Join(dir, "database"))
		if err != nil {
			return err
		}
		defer file.Close()
		cmd.Stdin = file
	}
	return cmd.Run()
}

// 老备份缺少迁移清单。先在空库中还原并升级，避免新表残留使创建表的迁移失败。
func (b Manifest) upgrade(t backupTarget, dir string) error {
	if t.application == nil {
		return nil
	}
	source, err := schema.Application(t.ctx, t.application(), "")
	if err != nil {
		return err
	}
	var names []string
	for _, m := range source.Migrations {
		names = append(names, m.Name)
	}
	slices.Sort(names)
	if slices.Equal(names, b.Migrations) {
		return nil
	}
	return source.WithTemporaryDatabase(t.ctx, filepath.Join(dir, "database"), func(ctx context.Context, name string) error {
		t.name = name
		if t.dialect != db.SQLite {
			if err := t.importDump(ctx, dir); err != nil {
				return fmt.Errorf("导入临时库失败: %w", err)
			}
		}
		migrator := db.Migrator{DB: db.From(ctx), Migrations: source.Migrations}
		status, err := migrator.Status(ctx)
		if err != nil {
			return err
		}
		for _, migration := range status {
			if !migration.Registered && source.Dump == nil {
				return errors.New("备份使用了当前应用未注册的迁移，请核对应用版本")
			}
		}
		if _, err := migrator.Migrate(ctx); err != nil {
			return err
		}
		if t.dialect == db.SQLite {
			return nil
		}
		return t.export(ctx, dir)
	})
}

func (b Manifest) restore(ctx context.Context, t backupTarget) error {
	dir, err := os.MkdirTemp("", "admin-restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err = b.unpack(ctx, dir); err != nil {
		return err
	}
	if err := b.upgrade(t, dir); err != nil {
		if _, ok := errors.AsType[*db.QueryError](err); ok {
			slog.ErrorContext(ctx, "备份结构升级失败", "backup", b.ID, "error", err)
			return errors.New("备份结构升级失败，未覆盖目标数据库。请检查迁移和临时库权限")
		}
		return fmt.Errorf("备份结构升级失败，未覆盖目标数据库: %w", err)
	}
	// Set the same pause signal as queue:pause. Do not remove an existing pause.
	const ttl = 70 * time.Minute
	active, err := cache.Add(ctx, TempRestoring, b.ID, ttl)
	if err != nil {
		return err
	}
	if !active {
		return errors.New("已有恢复任务正在运行")
	}
	defer cache.Forget(context.WithoutCancel(ctx), TempRestoring)
	paused, err := cache.Add(ctx, queuesPaused, true, ttl)
	if err != nil {
		return err
	}
	if paused {
		defer cache.Forget(context.WithoutCancel(ctx), queuesPaused)
	}
	if err := t.importDump(ctx, dir); err != nil {
		return fmt.Errorf("恢复失败，数据库可能已部分写入，请核查: %w", err)
	}
	if err := cache.Forget(ctx, TempSettings); err != nil {
		slog.WarnContext(ctx, "数据库已恢复，清理站点缓存失败", "error", err)
	}
	return nil
}

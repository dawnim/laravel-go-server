package services

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/storage"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/models"
)

type Backup struct {
	ID                string `json:"id"`
	PlanID            int64  `json:"plan_id"`
	Name              string `json:"name"`
	Connection        string `json:"connection"`
	Database          string `json:"database"`
	Dialect           string `json:"dialect"`
	DatabaseVersion   string `json:"database_version"`
	Version           string `json:"version"`
	Environment       string `json:"environment"`
	Timezone          string `json:"timezone"`
	Disk              string `json:"disk"`
	Objects           string `json:"objects"`
	Size              int64  `json:"size"`
	Checksum          string `json:"checksum"`
	CreatedAt         int64  `json:"created_at"`
	FinishedAt        int64  `json:"finished_at"`
	Error             string `json:"error"`
	Status            string `json:"status"`
	Weekly            bool   `json:"weekly"`
	RestoreStatus     string `json:"restore_status"`
	RestoreError      string `json:"restore_error"`
	RestoreAt         int64  `json:"restore_at"`
	RestoreFinishedAt int64  `json:"restore_finished_at"`
}

type Manifest struct {
	Backup
	Migrations  []string `json:"migrations,omitempty"`
	Target      string   `json:"target"`
	Token       string   `json:"token"`
	Operator    int64    `json:"operator"`
	DailyLimit  int      `json:"daily_limit"`
	WeeklyLimit int      `json:"weekly_limit"`
}

type backupTarget struct {
	ctx         context.Context
	dialect     db.Dialect
	url         *url.URL
	name        string
	fingerprint string
	application func() laravel.Options
}

func resolveTarget(ctx context.Context, name string) (backupTarget, error) {
	cfg := config.From(ctx).Database
	conn := cfg.Connection
	if name == "" || name == "default" {
		name = cfg.Default
	}
	if name != "" {
		var ok bool
		conn, ok = cfg.Connections[name]
		if !ok {
			return backupTarget{}, web.Errorf(422, "未配置该数据库连接")
		}
		ctx = db.Connection(ctx, name)
	}
	ctx = db.From(ctx).Writer().Context(ctx)
	u, err := url.Parse(cmp.Or(conn.WriteURL, conn.URL))
	if err != nil || u.Scheme == "" || conn.Password != nil {
		return backupTarget{}, web.Errorf(422, "请使用配置了固定连接地址的数据库")
	}
	t := backupTarget{ctx: ctx, dialect: db.From(ctx).Dialect(), url: u, name: strings.TrimPrefix(u.Path, "/")}
	if name == cfg.Default {
		t.application = laravel.ServicesOf[*Operations](ctx).Application
	}
	switch t.dialect {
	case db.SQLite:
		t.name, err = db.SelectOne[string](ctx, "SELECT file FROM pragma_database_list WHERE name='main'")
		if err != nil {
			return backupTarget{}, err
		}
		if t.name == "" {
			return backupTarget{}, web.Errorf(422, "内存数据库不支持在线备份")
		}
	case db.MariaDB, db.MySQL, db.Postgres:
		if t.name == "" || strings.HasPrefix(t.name, "-") || u.Hostname() == "" {
			return backupTarget{}, web.Errorf(422, "请指定实际的数据库主机及名称")
		}
	default:
		return backupTarget{}, web.Errorf(422, "该数据库尚不支持备份")
	}
	t.fingerprint = fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s/%s/%s", t.dialect, u.Host, t.name))))
	return t, nil
}

func DatabaseQueue(cfg *config.Config, connection string) string {
	if connection == "" || connection == "default" {
		connection = cmp.Or(cfg.Database.Default, "default")
	}
	return "database-" + connection
}

func DatabaseLock(connection string) *cache.AtomicLock {
	return cache.Lock(fmt.Sprintf(LockDatabase, cmp.Or(connection, "default")), 2*time.Hour)
}

func backupDisk(ctx context.Context, name string) (*storage.Disk, error) {
	ops := laravel.ServicesOf[*Operations](ctx)
	if slices.Contains(ops.Disks, name) {
		switch cfg := config.From(ctx).Filesystems.Disks[name].(type) {
		case config.LocalDisk:
			if !cfg.Public {
				return storage.From(ctx).Disk(name), nil
			}
		case config.S3Disk:
			if cfg.URL == "" {
				return storage.From(ctx).Disk(name), nil
			}
		}
	}
	return nil, web.Errorf(422, "请选择已配置的私有备份磁盘")
}

func ValidatePlan(ctx context.Context, plan *models.AdminBackupPlan) error {
	if plan.Name == "" || plan.Daily < 1 || plan.Daily > 365 || plan.Weekly < 0 || plan.Weekly > 52 {
		return web.Errorf(422, "请输入计划名称，日备 1 至 365 份，周备 0 至 52 份")
	}
	if _, err := backupDisk(ctx, plan.Disk); err != nil {
		return err
	}
	if _, err := resolveTarget(ctx, plan.Connection); err != nil {
		return err
	}
	var err error
	plan.NextAt, err = NextRun(ctx, DailyCron(plan.Time), plan.Timezone, plan.Enabled)
	return err
}

func NewBackup(ctx context.Context, p models.AdminBackupPlan, operator int64) (Manifest, error) {
	t, err := resolveTarget(ctx, p.Connection)
	if err != nil {
		return Manifest{}, err
	}
	b := Manifest{
		Backup: Backup{
			ID: strings.ToLower(rand.Text()), Name: p.Name, PlanID: p.ID, Connection: p.Connection, Database: path.Base(t.name),
			Disk: p.Disk, Timezone: p.Timezone, Environment: string(config.From(ctx).App.Env), Version: laravel.ServicesOf[*Operations](ctx).Version,
			Dialect: t.dialect.String(), CreatedAt: date.Now(ctx).Unix(), Status: "queued",
		},
		Target: t.fingerprint, Token: rand.Text(), Operator: operator, DailyLimit: p.Daily, WeeklyLimit: p.Weekly,
	}
	return b, b.save(ctx)
}

func backupRoot(ctx context.Context) string {
	return "admin/backups/" + string(config.From(ctx).App.Env) + "/"
}

func (b Manifest) save(ctx context.Context) error {
	disk, err := backupDisk(ctx, b.Disk)
	if err != nil {
		return err
	}
	payload, err := crypt.Encrypt(ctx, b)
	if err != nil {
		return err
	}
	dir := backupRoot(ctx)
	// Audit events have their own immutable paths outside the restored database.
	if b.RestoreStatus != "" {
		event := dir + "audit/" + b.ID + "-" + b.Token + "-" + b.RestoreStatus + ".enc"
		if err := disk.Put(ctx, event, []byte(payload)); err != nil {
			return err
		}
	}
	return disk.Put(ctx, dir+"records/"+b.ID+".enc", []byte(payload))
}

var backupID = regexp.MustCompile("^[a-z2-7]{26}$")

func readBackup(ctx context.Context, diskName, id string) (Manifest, error) {
	disk, err := backupDisk(ctx, diskName)
	if err != nil {
		return Manifest{}, err
	}
	data, err := disk.Get(ctx, backupRoot(ctx)+"records/"+id+".enc")
	if err != nil {
		return Manifest{}, err
	}
	b, err := crypt.Decrypt[Manifest](ctx, string(data))
	if err != nil || b.ID != id || b.Disk != diskName || b.Environment != string(config.From(ctx).App.Env) {
		return Manifest{}, errors.New("备份清单校验失败")
	}
	return b, nil
}

func FindBackup(ctx context.Context, id string) (Manifest, error) {
	if backupID.MatchString(id) {
		for _, name := range laravel.ServicesOf[*Operations](ctx).Disks {
			b, err := readBackup(ctx, name, id)
			if !errors.Is(err, fs.ErrNotExist) {
				return b, err
			}
		}
	}
	return Manifest{}, web.Errorf(404, "备份不存在")
}

func Backups(ctx context.Context) ([]Backup, error) {
	var rows []Backup
	for _, name := range laravel.ServicesOf[*Operations](ctx).Disks {
		disk, err := backupDisk(ctx, name)
		if err != nil {
			return nil, err
		}
		for file, err := range disk.Files(ctx, backupRoot(ctx)+"records") {
			if err != nil {
				return nil, err
			}
			id := strings.TrimSuffix(path.Base(file), ".enc")
			if !backupID.MatchString(id) {
				continue
			}
			b, err := readBackup(ctx, name, id)
			if err != nil {
				return nil, err
			}
			rows = append(rows, b.Backup)
		}
	}
	slices.SortFunc(rows, func(a, b Backup) int { return cmp.Or(cmp.Compare(b.CreatedAt, a.CreatedAt), cmp.Compare(b.ID, a.ID)) })
	return rows, nil
}

func (b *Manifest) QueueRestore(ctx context.Context, operator int64) error {
	if b.Status != "success" || b.RestoreStatus == "queued" || b.RestoreStatus == "running" {
		return web.Errorf(409, "该备份当前无法恢复")
	}
	if _, err := b.target(ctx); err != nil {
		return err
	}
	b.Token, b.Operator = rand.Text(), operator
	b.RestoreStatus, b.RestoreError = "queued", ""
	b.RestoreAt, b.RestoreFinishedAt = date.Now(ctx).Unix(), 0
	return b.save(ctx)
}

func (b Manifest) target(ctx context.Context) (backupTarget, error) {
	t, err := resolveTarget(ctx, b.Connection)
	if err != nil {
		return backupTarget{}, err
	}
	if t.fingerprint != b.Target || b.Environment != string(config.From(ctx).App.Env) {
		return backupTarget{}, web.Errorf(409, "当前连接与备份来源不一致")
	}
	return t, nil
}

func (b *Manifest) Finish(ctx context.Context, restore bool, problem error) error {
	status, message := "success", ""
	if problem != nil {
		status, message = "failed", problem.Error()
	}
	if restore {
		b.RestoreStatus, b.RestoreError, b.RestoreFinishedAt = status, message, date.Now(ctx).Unix()
	} else {
		b.Status, b.Error, b.FinishedAt = status, message, date.Now(ctx).Unix()
	}
	err := errors.Join(problem, b.save(ctx))
	b.alert(ctx, restore, err != nil)
	return err
}

func (b *Manifest) Execute(ctx context.Context, restore bool) error {
	if restore {
		b.RestoreStatus = "running"
	} else {
		b.Status = "running"
	}
	if err := b.save(ctx); err != nil {
		return err
	}
	t, err := b.target(ctx)
	if err == nil {
		if restore {
			err = b.restore(ctx, t)
		} else {
			err = b.dump(ctx, t)
		}
	}
	complete, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err = b.Finish(complete, restore, err); err != nil || restore {
		return err
	}
	return b.retain(complete)
}

func (b Manifest) retain(ctx context.Context) error {
	records, err := Backups(ctx)
	if err != nil {
		return err
	}
	location, err := time.LoadLocation(b.Timezone)
	if err != nil {
		return err
	}
	weeks := map[[2]int]bool{}
	count := 0
	for _, item := range records {
		if item.PlanID != b.PlanID || item.Status != "success" || item.Connection != b.Connection {
			continue
		}
		prior, err := readBackup(ctx, item.Disk, item.ID)
		if err != nil {
			return err
		}
		if prior.Target != b.Target {
			continue
		}
		year, week := time.Unix(item.CreatedAt, 0).In(location).ISOWeek()
		key := [2]int{year, week}
		weekly := !weeks[key] && len(weeks) < b.WeeklyLimit
		weeks[key] = true
		count++
		if count > b.DailyLimit && !weekly && item.RestoreStatus != "running" && item.RestoreStatus != "queued" {
			disk := storage.From(ctx).Disk(item.Disk)
			root := backupRoot(ctx)
			if err := disk.Delete(ctx, root+"archives/"+item.ID+".enc"); err != nil {
				return err
			}
			if err := disk.Delete(ctx, root+"records/"+item.ID+".enc"); err != nil {
				return err
			}
		} else if weekly != item.Weekly {
			prior.Weekly = weekly
			if err := prior.save(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

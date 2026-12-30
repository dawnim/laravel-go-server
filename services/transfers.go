package services

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/cache"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/models"
)

type TransferResource struct {
	Keys, Search []string
	Fields       []models.FieldPermission
	Name, Label  string
	Allow        TransferPolicy
	Columns      []string
	Count        func(context.Context, models.TransferFilters) (int, error)
	Each         func(context.Context, models.TransferFilters, func([]string) error) error
	Import       func(context.Context, models.AdminUser, models.AdminTransfer, io.Reader, func(context.Context, int) error) (int, error)
}

func (spec TransferResource) Export(ctx context.Context, t models.AdminTransfer) (string, int, error) {
	count := 0
	file, err := MakeSheet(t.Format, spec.Columns, func(write func([]string) error) error {
		return spec.Each(ctx, t.Filters.V, func(values []string) error {
			if err := write(values); err != nil {
				return err
			}
			count++
			if t.ID != 0 && count%1000 == 0 && t.Count > 0 {
				_, err := model.Query[models.AdminTransfer]().WhereEq("id", t.ID).WhereEq("status", "running").Update(ctx, db.Values{"progress": min(95, count*95/t.Count), "updated_at": date.Now(ctx).Unix()})
				return err
			}
			return nil
		})
	})
	return file, count, err
}

type transferRegistry struct{ resources map[string]TransferResource }

// RegisterTransferResource registers the same resource for both HTTP and queue roles.
// The host's Register function can add resources without modifying the worker.
func RegisterTransferResource(r *laravel.Registrar, spec TransferResource) {
	registry := laravel.Builder[transferRegistry](r)
	if registry.resources == nil {
		registry.resources = map[string]TransferResource{}
	}
	if _, exists := registry.resources[spec.Name]; exists {
		panic("duplicate transfer resource: " + spec.Name)
	}
	registry.resources[spec.Name] = spec
}

func TransferFor(ctx context.Context, user *models.AdminUser, t models.AdminTransfer) (TransferResource, error) {
	spec, ok := laravel.ServicesOf[*transferRegistry](ctx).resources[t.Resource]
	if !ok || user == nil || user.ID != t.UserID || user.Status != 1 || spec.Allow == nil || !spec.Allow(ctx, user, t) {
		return TransferResource{}, web.Errorf(403, "无权访问该任务")
	}
	action := "export"
	if t.Kind == "import" {
		action = "write"
	}
	filters := t.Filters.V
	for _, field := range spec.Fields {
		allowed := func(op string) bool {
			return models.AllowField(spec.Fields, field.Name, op, "app."+spec.Name, user.Can)
		}
		included := spec.Keys == nil || slices.Contains(spec.Keys, field.Name)
		filtered := filters.Keyword != "" && (spec.Search == nil || slices.Contains(spec.Search, field.Name)) ||
			filters.Status != 0 && field.Name == "status" || filters.Name != "" && field.Name == "name" || filters.Code != "" && field.Name == "code"
		if included && !allowed(action) || filtered && !allowed("filter") {
			return TransferResource{}, web.Errorf(403, "没有该字段的导入或导出权限")
		}
	}
	return spec, nil
}

func CreateTransfer(ctx context.Context, t *models.AdminTransfer, input *web.Upload) error {
	name, err := DefaultDisk(ctx)
	if err != nil {
		return err
	}
	t.Disk = name
	disk, err := PrivateDisk(ctx, t.Disk)
	if err != nil {
		return err
	}
	t.Status = "waiting"
	t.Path = "admin/transfers/" + rand.Text() + "." + t.Format
	t.ExpiresAt = date.Now(ctx).Add(7 * 24 * time.Hour).Unix()
	if input != nil {
		stream, err := input.Open()
		if err != nil {
			return err
		}
		defer stream.Close()
		if err = disk.WriteStream(ctx, t.Path, stream); err != nil {
			return err
		}
	}
	if err := model.Create(ctx, t); err != nil {
		if input != nil {
			_ = disk.Delete(ctx, t.Path)
		}
		return err
	}
	return nil
}

func RunTransfer(ctx context.Context, id int64) error {
	lock := cache.Lock(LockTransfer+strconv.FormatInt(id, 10), 90*time.Second)
	return lock.BlockRun(ctx, 3*time.Second, func(ctx context.Context) error {
		t, err := model.Find[models.AdminTransfer](ctx, id)
		if err != nil {
			return err
		}
		if t.Status != "waiting" && t.Status != "running" {
			return nil
		}
		if t.ExpiresAt <= date.Now(ctx).Unix() {
			return web.Errorf(410, "申请已过期")
		}
		user, err := model.Find[models.AdminUser](ctx, t.UserID)
		if db.IsNotFound(err) {
			return web.Errorf(403, "申请人已停用")
		}
		if err != nil {
			return err
		}
		if err = user.LoadGrants(ctx); err != nil {
			return err
		}
		ctx = auth.WithUser(ctx, &user)
		spec, err := TransferFor(ctx, &user, t)
		if err != nil {
			return err
		}
		n, err := model.Query[models.AdminTransfer]().WhereEq("id", id).WhereIn("status", []string{"waiting", "running"}).Update(ctx, db.Values{"status": "running", "progress": 1, "updated_at": date.Now(ctx).Unix()})
		if err != nil {
			return err
		}
		if n == 0 && t.Status == "waiting" {
			return nil
		}
		disk, err := PrivateDisk(ctx, t.Disk)
		if err != nil {
			return err
		}

		finish := func(ctx context.Context, count int) error {
			now := date.Now(ctx)
			n, err := model.Query[models.AdminTransfer]().WhereEq("id", id).WhereEq("status", "running").Update(ctx, db.Values{"status": "success", "count": count, "progress": 100, "updated_at": now.Unix(), "expires_at": now.Add(7 * 24 * time.Hour).Unix()})
			if err != nil {
				return err
			}
			if n != 1 {
				return web.Errorf(409, "任务状态已更改")
			}
			if t.Kind == "export" {
				if err := Notify(ctx, t.UserID, "导出完成", t.Name, "/exports"); err != nil {
					return err
				}
				return dispatchInbox(ctx, "export.updated", id, 0, t.UserID)
			}
			return nil
		}
		if t.Kind == "import" {
			src, err := disk.ReadStream(ctx, t.Path)
			if err != nil {
				return err
			}
			defer src.Close()
			_, err = spec.Import(ctx, user, t, src, finish)
			return err
		}
		path, count, err := spec.Export(ctx, t)
		if err != nil {
			return err
		}
		defer os.Remove(path)
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		if err = disk.WriteStream(ctx, t.Path, file); err != nil {
			return err
		}
		err = db.Transaction(ctx, func(ctx context.Context) error { return finish(ctx, count) })
		if err != nil {
			_ = disk.Delete(ctx, t.Path)
		}
		return err
	})
}

func FailTransfer(ctx context.Context, id int64, cause error) error {
	var input *web.Error
	summary := "处理失败，请稍后重试"
	if errors.As(cause, &input) && input.Status < 500 {
		summary = input.Message
	}
	return db.Transaction(ctx, func(ctx context.Context) error {
		t, err := model.Find[models.AdminTransfer](ctx, id)
		if err != nil {
			return err
		}
		n, err := model.Query[models.AdminTransfer]().WhereEq("id", id).WhereIn("status", []string{"waiting", "running"}).Update(ctx, db.Values{"status": "failed", "error": summary, "updated_at": date.Now(ctx).Unix()})
		if err != nil || n == 0 {
			return err
		}
		if t.Kind == "export" {
			if err := Notify(ctx, t.UserID, "导出失败", t.Name, "/exports"); err != nil {
				return err
			}
			return dispatchInbox(ctx, "export.updated", id, 0, t.UserID)
		}
		return nil
	})
}

func ExpireTransfers(ctx context.Context) error {
	now := date.Now(ctx).Unix()
	tasks, err := model.Query[models.AdminTransfer]().WhereNe("status", "expired").Where("expires_at", "<=", now).Limit(500).Get(ctx)
	if err != nil {
		return err
	}
	for _, t := range tasks {
		_, err := cache.Lock(LockTransfer+strconv.FormatInt(t.ID, 10), 90*time.Second).Run(ctx, func(ctx context.Context) error {
			current, err := model.Find[models.AdminTransfer](ctx, t.ID)
			if err != nil || current.ExpiresAt > now {
				return err
			}
			disk, err := PrivateDisk(ctx, current.Disk)
			if err != nil {
				return err
			}
			if err = disk.Delete(ctx, current.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("清理文件 %d: %w", t.ID, err)
			}
			_, err = model.Query[models.AdminTransfer]().WhereEq("id", t.ID).Update(ctx, db.Values{"status": "expired", "updated_at": now})
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

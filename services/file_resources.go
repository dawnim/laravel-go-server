package services

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"slices"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/models"
)

// The host resolves titles and links under its own policies. Stored table names are never SQL input.
type FileResources struct {
	Scopes             map[string]string
	PreviewPermissions map[string]string
	Describe           func(*web.Request, []FileUsage) error
	hours              int
}

type FileUsage struct {
	models.AdminAttachment
	ScopeTitle string `json:"scope_title"`
	Title      string `json:"title"`
	Link       string `json:"link"`
}

func (f *FileResources) Labels() map[string]string {
	labels := map[string]string{
		"library": "附件图库", "personal": "个人上传", "message": "后台聊天",
		"avatar": "后台头像", "logo": "系统图标", "setting_image": "系统配置",
	}
	maps.Copy(labels, f.Scopes)
	return labels
}

// BindAttachments runs in the business transaction, after the new record has an ID.
func BindAttachments(ctx context.Context, table string, resourceID int64, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	if table == "" || resourceID <= 0 {
		return web.Errorf(422, "缺少附件关联记录")
	}
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	q := db.Table("admin_attachments").WhereIn("id", ids).WhereNotIn("scope", []string{"library", "personal"})
	available := q.WhereEq("resource_id", 0).WhereEq("resource_table", "")
	updated, err := available.Update(ctx, db.Values{"resource_table": table, "resource_id": resourceID})
	if err != nil || updated == int64(len(ids)) {
		return err
	}
	n, err := q.WhereEq("resource_table", table).WhereEq("resource_id", resourceID).Count(ctx)
	if err != nil {
		return err
	}
	if n != len(ids) {
		return web.Errorf(409, "附件不存在或已关联其他记录")
	}
	return nil
}

// FileInventory derives counts and status from live references. Retention only suppresses review.
func FileInventory(ctx context.Context, id int64) *db.Query {
	refs := db.Table("admin_attachments as a").LeftJoin("admin_attachment_shares as s", "s.attachment_id", "=", "a.id").
		Select("a.file_id").SelectRaw(`
			SUM(CASE WHEN a.scope = 'library' THEN 1 ELSE 0 END) AS library_count,
			SUM(CASE WHEN a.scope = 'personal' THEN 1 ELSE 0 END) AS personal_count,
			SUM(CASE WHEN a.scope NOT IN ('library','personal') THEN 1 ELSE 0 END) AS reference_count,
			COUNT(s.id) AS share_count,
			MAX(CASE WHEN a.scope NOT IN ('library','personal') AND (a.resource_id = 0 OR a.resource_table = '') THEN 1 ELSE 0 END) AS incomplete,
			MAX(a.updated_at) AS last_use`).GroupBy("a.file_id")
	files := db.Table("admin_files as f")
	if id > 0 {
		refs = refs.WhereEq("a.file_id", id)
		files = files.WhereEq("f.id", id)
	}
	cutoff := date.Now(ctx).Add(-time.Duration(laravel.ServicesOf[*FileResources](ctx).hours) * time.Hour).Unix()
	rows := files.LeftJoinSub(refs, "a", "a.file_id", "=", "f.id").Select("f.*").SelectRaw(`
		COALESCE(a.library_count,0) AS library_count, COALESCE(a.personal_count,0) AS personal_count,
		COALESCE(a.reference_count,0) AS reference_count, COALESCE(a.share_count,0) AS share_count,
		CASE WHEN a.incomplete = 1 THEN 'unknown'
		     WHEN a.reference_count > 0 THEN 'used'
		     WHEN a.library_count > 0 OR a.share_count > 0 THEN 'library'
		     WHEN a.last_use > ? THEN 'personal'
		     WHEN f.retained_at = 0 AND (a.personal_count > 0 OR f.unreferenced_at BETWEEN 1 AND ?) THEN 'pending'
		     ELSE 'unlinked' END AS status`, cutoff, cutoff)
	return db.TableSub(rows, "files")
}

func ScanFiles(ctx context.Context) (int, error) {
	start := time.Now()
	log := models.AdminTaskLog{Name: "admin:files-scan", Status: "success", CreatedAt: date.Now(ctx).Unix()}
	// Catch imports and old deletions that did not record the last release.
	_, err := orphanFiles().WhereEq("unreferenced_at", 0).Update(ctx, db.Values{"unreferenced_at": log.CreatedAt})
	var count int
	if err == nil {
		count, err = FileInventory(ctx, 0).WhereEq("status", "pending").Count(ctx)
	}
	if err != nil {
		log.Status, log.Error = "failed", err.Error()
	}
	log.DurationMs = time.Since(start).Milliseconds()
	return count, errors.Join(err, model.Create(ctx, &log))
}

// DeleteFile serializes with uploads. Business writers lock their source attachment before binding it.
func DeleteFile(r *web.Request, file models.AdminFile) (bool, error) {
	deleted := false
	err := withFile(r, file.SHA256, func(ctx context.Context) error {
		return db.Transaction(ctx, func(ctx context.Context) error {
			refs := db.Table("admin_attachments").WhereEq("file_id", file.ID)
			if _, err := refs.LockForUpdate().Pluck[int64](ctx, "id"); err != nil {
				return err
			}
			current, err := model.Query[models.AdminFile]().LockForUpdate().Find(ctx, file.ID)
			if db.IsNotFound(err) {
				return nil
			}
			if err != nil {
				return err
			}
			eligible, err := FileInventory(ctx, file.ID).WhereIn("status", []string{"pending", "unlinked"}).Exists(ctx)
			if err != nil || !eligible {
				return err
			}
			disk, err := PrivateDisk(ctx, current.Disk)
			if err != nil {
				return err
			}
			if _, err = refs.WhereEq("scope", "personal").Delete(ctx); err != nil {
				return err
			}
			if err = Audit(ctx, r, "files", "destroy", current.ID, current, nil); err != nil {
				return err
			}
			n, err := orphanFiles().WhereEq("id", current.ID).Delete(ctx)
			if err != nil {
				return err
			}
			if n != 1 {
				return web.Errorf(409, "文件已被使用")
			}
			for _, path := range []string{current.Thumbnail, current.Path} {
				if path == "" {
					continue
				}
				if err = disk.Delete(ctx, path); err != nil && !errors.Is(err, fs.ErrNotExist) {
					return err
				}
			}
			deleted = true
			return nil
		})
	})
	return deleted, err
}

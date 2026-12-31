package files

import (
	"context"
	"fmt"
	"slices"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/handlers/attachments"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

type Filters struct {
	Page     int    `json:"page"`
	PerPage  *int   `json:"per_page"`
	Status   string `json:"status"`
	Retained bool   `json:"retained"`
	SHA256   string `json:"sha256"`
	Mime     string `json:"mime"`
	Disk     string `json:"disk"`
	Scope    string `json:"scope"`
	From     int64  `json:"from"`
	Until    int64  `json:"until"`
}

type Resource struct {
	models.AdminFile
	LibraryCount   int    `json:"library_count"`
	PersonalCount  int    `json:"personal_count"`
	ReferenceCount int    `json:"reference_count"`
	ShareCount     int    `json:"share_count"`
	Status         string `json:"status"`
	Previewable    bool   `json:"-"`
	CanDelete      bool   `db:"-" json:"can_delete"`
	URL            string `db:"-" json:"url"`
}

func withPreview(r *web.Request, q *db.Query) *db.Query {
	me := models.CurrentUser(r)
	scopes := []string{"avatar", "logo", "library"}
	if me.CanAll("admin.settings.index") {
		scopes = append(scopes, "setting_image")
	}
	for scope, permission := range laravel.ServicesOf[*services.FileResources](r).PreviewPermissions {
		if me.CanAll(permission) {
			scopes = append(scopes, scope)
		}
	}
	refs := db.Table("admin_attachments").WhereColumn("file_id", "=", "files.id").WhereIn("scope", scopes)
	owner := services.Owner{Type: "admin", ID: me.ID}
	if !owner.CanBrowseUserFiles(r) {
		refs = refs.WhereGroup(func(q *db.Query) *db.Query {
			return q.WhereNe("scope", "library").OrWhereEq("owner_type", "admin")
		})
	}
	return q.Select("files.*").SelectExists(refs, "previewable")
}

func (f *Resource) present(r *web.Request) {
	f.CanDelete = f.Status == "unlinked" || f.Status == "pending"
	// A private message or draft alone does not grant access to its contents.
	if slices.Contains(services.ImageTypes, f.Mime) && models.CurrentUser(r).CanAll("admin.attachments.download") && (f.Previewable || f.CanDelete) {
		f.URL = fmt.Sprintf("/admin/files/%d/preview", f.ID)
	}
}

type Stats struct {
	Count   int   `json:"count"`
	Size    int64 `json:"size"`
	Saved   int64 `json:"saved"`
	Pending int   `json:"pending"`
}

func Index(r *web.Request) *web.Response {
	f, err := r.Query[Filters]()
	if err != nil {
		return web.Fail(err)
	}
	all := services.FileInventory(r, 0)
	q := all.WhereEqIf(f.Disk != "", "disk", f.Disk)
	switch f.Status {
	case "unlinked":
		q = q.WhereIn("status", []string{"unlinked", "pending", "personal"})
	case "":
	default:
		q = q.WhereEq("status", f.Status)
	}
	if f.Retained {
		q = q.WhereGt("retained_at", 0)
	}
	if f.Scope != "" {
		q = q.WhereIn("id", db.Table("admin_attachments").Select("file_id").WhereEq("scope", f.Scope))
	}
	if f.From > 0 {
		q = q.WhereGe("created_at", f.From)
	}
	if f.Until > 0 {
		q = q.WhereLt("created_at", f.Until)
	}
	if hash := strings.TrimSpace(f.SHA256); hash != "" {
		q = q.Where("sha256", "like", strings.ToLower(hash)+"%")
	}
	switch f.Mime {
	case "image", "audio", "video":
		q = q.Where("mime", "like", f.Mime+"/%")
	case "":
	default:
		q = q.WhereEq("mime", f.Mime)
	}
	page := (handlers.Filters{Page: f.Page, PerPage: f.PerPage}).Pagination()
	rows, err := withPreview(r, q).OrderByDesc("id").Paginate[Resource](r, page)
	if err != nil {
		return web.Fail(err)
	}
	items := rows.Items()
	for i := range items {
		items[i].present(r)
	}
	stats, err := all.SelectRaw(`COUNT(*) AS count, COALESCE(SUM(size),0) AS size,
		COALESCE(SUM(CASE WHEN status='pending' THEN 1 ELSE 0 END),0) AS pending,
		COALESCE(SUM(CASE WHEN library_count + personal_count + reference_count > 1
			THEN size * (library_count + personal_count + reference_count - 1) ELSE 0 END),0) AS saved`).First[Stats](r)
	if err != nil {
		return web.Fail(err)
	}
	disks, err := db.Table("admin_files").Distinct().OrderBy("disk").Pluck[string](r, "disk")
	if err != nil {
		return web.Fail(err)
	}
	return handlers.OK(map[string]any{
		"items": items, "total": rows.Total(), "page": page.Number, "per_page": page.Size,
		"stats": stats, "disks": disks, "scopes": laravel.ServicesOf[*services.FileResources](r).Labels(),
	})
}

func resource(r *web.Request) (Resource, error) {
	id, err := handlers.ID(r)
	if err != nil {
		return Resource{}, err
	}
	file, err := withPreview(r, services.FileInventory(r, id)).First[Resource](r)
	file.present(r)
	return file, err
}

func Show(r *web.Request) *web.Response {
	file, err := resource(r)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := model.Query[models.AdminAttachment]().WhereEq("file_id", file.ID).OrderByDesc("id").Get(r)
	if err != nil {
		return web.Fail(err)
	}
	me := models.CurrentUser(r)
	browseUsers := services.Owner{Type: "admin", ID: me.ID}.CanBrowseUserFiles(r)
	for i := range rows {
		a := &rows[i]
		if a.OwnerType == "user" {
			a.CategoryID = 0
		}
		if a.Scope == "message" || a.Scope == "personal" || a.Scope == "library" && a.OwnerType == "user" && !browseUsers {
			a.Name, a.UserID = "", 0
		}
	}
	if err := attachments.LoadUploaders(r, rows); err != nil {
		return web.Fail(err)
	}
	shares, err := db.Table("admin_attachment_shares as s").Join("admin_attachments as a", "a.id", "=", "s.attachment_id").WhereEq("a.file_id", file.ID).Pluck[int64](r, "s.attachment_id")
	if err != nil {
		return web.Fail(err)
	}
	reg := laravel.ServicesOf[*services.FileResources](r)
	labels := reg.Labels()
	usage := make([]services.FileUsage, len(rows))
	for i, a := range rows {
		a.Shared = slices.Contains(shares, a.ID)
		a.URL = ""
		row := services.FileUsage{AdminAttachment: a, ScopeTitle: labels[a.Scope]}
		if row.ScopeTitle == "" {
			row.ScopeTitle = a.Scope
		}
		switch a.Scope {
		case "avatar":
			if me.CanAll("admin.users.index") {
				row.Title, row.Link = a.UploaderName, "/system/users"
			}
		case "logo", "setting_image":
			if me.Can("admin.settings.index") {
				row.Title, row.Link = row.ScopeTitle, "/system/settings"
			}
		}
		usage[i] = row
	}
	if reg.Describe != nil {
		if err := reg.Describe(r, usage); err != nil {
			return web.Fail(err)
		}
	}
	return handlers.OK(struct {
		Resource
		Path        string               `json:"path"`
		Thumbnail   string               `json:"thumbnail"`
		Attachments []services.FileUsage `json:"attachments"`
	}{file, file.Path, file.Thumbnail, usage})
}

func Preview(r *web.Request) *web.Response {
	file, err := resource(r)
	if err != nil {
		return web.Fail(err)
	}
	if file.URL == "" {
		return handlers.Error(404, "图片不存在")
	}
	disk, err := services.PrivateDisk(r, file.Disk)
	if err != nil {
		return web.Fail(err)
	}
	if r.URL.Query().Get("thumb") == "1" && file.Thumbnail != "" {
		file.Path, file.Mime = file.Thumbnail, "image/jpeg"
	}
	return web.DiskFile(disk, file.Path).WithHeader("Content-Type", file.Mime).WithHeader("Cache-Control", "private, no-store").WithHeader("X-Content-Type-Options", "nosniff")
}

func Scan(r *web.Request) *web.Response {
	count, err := services.ScanFiles(r)
	return handlers.Result(map[string]int{"pending": count}, err)
}

type Retention struct {
	IDs      []int64 `json:"ids"`
	Retained *bool   `json:"retained"`
}

func Update(r *web.Request) *web.Response {
	in, err := r.Bind[Retention]()
	if err != nil {
		return web.Fail(err)
	}
	if in.Retained == nil || len(in.IDs) == 0 || len(in.IDs) > 100 {
		return handlers.Error(422, "请选择 1 至 100 个文件和保留状态")
	}
	var at int64
	if *in.Retained {
		at = date.Now(r).Unix()
	}
	err = db.Transaction(r, func(ctx context.Context) error {
		q := db.Table("admin_files").WhereIn("id", in.IDs)
		items, err := q.Select("id", "retained_at").OrderBy("id").LockForUpdate().Get[models.AdminFile](ctx)
		if err != nil {
			return err
		}
		values := db.Values{"retained_at": at}
		var changed []int64
		for _, file := range items {
			if (file.RetainedAt > 0) == *in.Retained {
				continue
			}
			if err := services.Audit(ctx, r, "files", "update", file.ID, db.Values{"retained_at": file.RetainedAt}, values); err != nil {
				return err
			}
			changed = append(changed, file.ID)
		}
		_, err = db.Table("admin_files").WhereIn("id", changed).Update(ctx, values)
		return err
	})
	return handlers.Result(nil, err)
}

func Destroy(r *web.Request) *web.Response {
	ids, err := handlers.RecordIDs(r)
	if err != nil {
		return web.Fail(err)
	}
	items, err := model.Query[models.AdminFile]().WhereIn("id", ids).Get(r)
	if err != nil {
		return web.Fail(err)
	}
	deleted := 0
	for _, file := range items {
		ok, err := services.DeleteFile(r, file)
		if err != nil {
			return web.Fail(err)
		}
		if ok {
			deleted++
		}
	}
	return handlers.OK(map[string]int{"deleted": deleted, "skipped": len(ids) - deleted})
}

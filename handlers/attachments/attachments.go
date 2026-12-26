package attachments

import (
	"context"
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/handlers/attachmentcategories"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

type Filters struct {
	Summary    bool   `json:"summary"`
	Page       int    `json:"page"`
	PerPage    *int   `json:"per_page"`
	Keyword    string `json:"keyword"`
	CategoryID *int64 `json:"category_id"`
	Images     bool   `json:"images"`
	CurrentRef int64  `json:"current_ref"`
	Disk       string `json:"disk"`
	SortBy     string `json:"sort_by"`
	SortOrder  string `json:"sort_order"`
}

func Disks(r *web.Request, o services.Owner) *web.Response {
	ids := o.BrowseLibrary(r).Select("file_id")
	return handlers.Result(db.Table("admin_files").WhereIn("id", ids).Distinct().OrderBy("disk").Pluck[string](r, "disk"))
}

func Index(r *web.Request, o services.Owner) *web.Response {
	f, err := r.Query[Filters]()
	if err != nil {
		return web.Fail(err)
	}
	q := o.BrowseLibrary(r)
	if f.SortBy == "created_at" && f.SortOrder == "asc" {
		q = q.OrderBy("created_at").OrderBy("id")
	} else {
		q = q.OrderByDesc("created_at").OrderByDesc("id")
	}
	if f.Disk != "" || f.Images {
		files := db.Table("admin_files").WhereColumn("admin_files.id", "=", "admin_attachments.file_id")
		if f.Disk != "" {
			files = files.WhereEq("disk", f.Disk)
		}
		if f.Images {
			files = files.WhereIn("mime", []string{"image/png", "image/jpeg", "image/webp", "image/gif", "image/avif"})
		}
		q = q.WhereExists(files)
	}
	if f.CategoryID != nil {
		if *f.CategoryID == 0 && o.Type == "admin" {
			q = q.WhereGroup(func(b *model.Builder[models.AdminAttachment]) *model.Builder[models.AdminAttachment] {
				return b.WhereEq("category_id", 0).OrWhereEq("owner_type", "user")
			})
		} else {
			q = q.WhereEq("owner_type", o.Type).WhereEq("category_id", *f.CategoryID)
		}
	}
	var data struct {
		handlers.Page[models.AdminAttachment]
		Summary    *attachmentcategories.Summary `json:"summary,omitempty"`
		SelectedID int64                         `json:"selected_id,omitempty"`
	}
	if f.Summary {
		data.Summary, err = attachmentcategories.Categories(r, o, true)
		if err != nil {
			return web.Fail(err)
		}
	}
	filters := handlers.Filters{Page: f.Page, PerPage: f.PerPage, Keyword: f.Keyword}
	// 默认列表已随分类统计得到总数，不必再次 COUNT 全库。
	if f.Summary && f.CategoryID == nil && f.Disk == "" && !f.Images && f.Keyword == "" {
		page := filters.Pagination()
		data.Page = handlers.Page[models.AdminAttachment]{Page: page.Number, PerPage: page.Size, Total: data.Summary.Total}
		data.Items, err = q.Offset(page.Offset()).Limit(page.Size).Get(r)
	} else {
		data.Page, err = handlers.List(r, q, filters, "name")
	}
	if err != nil {
		return web.Fail(err)
	}
	if err := services.LoadFiles(r, data.Items); err != nil {
		return web.Fail(err)
	}
	if o.Type == "admin" && r.URL.Query().Get("all") == "true" {
		if err := loadUploaders(r, data.Items); err != nil {
			return web.Fail(err)
		}
	}
	if f.Images && f.CurrentRef > 0 && o.Type == "admin" && models.CurrentUser(r).Can("admin.attachments.download") {
		// 已保存的图标和头像使用独立引用，只回显共享图库中的原件。
		ref := model.Query[models.AdminAttachment]().WhereEq("owner_type", "admin").WhereEq("id", f.CurrentRef).
			WhereIn("scope", []string{"avatar", "logo"}).Select("file_id")
		source, err := services.Library(o.Type, o.ID).WhereIn("file_id", ref).Value[int64](r, "id")
		if err != nil && !db.IsNotFound(err) {
			return web.Fail(err)
		}
		data.SelectedID = source
	}
	return handlers.OK(data)
}

func loadUploaders(ctx context.Context, items []models.AdminAttachment) error {
	for kind, table := range map[string]string{"admin": "admin_users", "user": "users"} {
		var ids []int64
		for _, item := range items {
			if item.OwnerType == kind {
				ids = append(ids, item.UserID)
			}
		}
		if len(ids) == 0 {
			continue
		}
		rows, err := db.Table(table).WhereIn("id", ids).Select("id", "name").Get[struct {
			ID   int64
			Name string
		}](ctx)
		if err != nil {
			return err
		}
		names := make(map[int64]string, len(rows))
		for _, row := range rows {
			names[row.ID] = row.Name
		}
		for i, item := range items {
			if item.OwnerType == kind {
				items[i].UploaderName = names[item.UserID]
				if kind == "user" {
					items[i].CategoryID = 0
					items[i].URL = fmt.Sprintf("/admin/attachments/%d/download", item.ID)
				}
			}
		}
	}
	return nil
}

type Input struct {
	File       *web.Upload `json:"file"`
	SHA256     string      `json:"sha256"`
	CategoryID *int64      `json:"category_id"`
	Scope      string      `json:"scope"`
}

func Store(r *web.Request, o services.Owner) *web.Response {
	in, err := r.Bind[Input]()
	if err != nil {
		return web.Fail(err)
	}
	if in.File == nil {
		return handlers.Error(422, "请选择文件")
	}
	if in.File.Size > services.DirectUploadSize {
		return handlers.Error(413, "超过 8 MiB 请使用分片上传")
	}
	file, err := in.File.Open()
	if err != nil {
		return web.Fail(err)
	}
	defer file.Close()
	info := services.FileInfo{Name: in.File.Name, SHA256: in.SHA256, Size: in.File.Size, CategoryID: in.CategoryID, Scope: in.Scope}
	return handlers.Result(o.StoreUpload(r, info, file))
}

func Preflight(r *web.Request, o services.Owner) *web.Response {
	var in struct {
		Files []services.FileInfo `json:"files"`
	}
	if err := r.BindInto(&in); err != nil {
		return web.Fail(err)
	}
	if limit := o.PreflightLimit(); len(in.Files) == 0 || len(in.Files) > limit {
		return handlers.Error(422, fmt.Sprintf("每次可预检 1 至 %d 个文件", limit))
	}

	items := make([]*models.AdminAttachment, len(in.Files))
	for i, file := range in.Files {
		item, err := o.Reuse(r, file)
		if err != nil {
			return web.Fail(err)
		}
		items[i] = item
	}
	return handlers.OK(map[string]any{"items": items})
}

type UpdateInput struct {
	Name       string `json:"name"`
	CategoryID int64  `json:"category_id"`
}

func Update(r *web.Request, o services.Owner) *web.Response {
	id, err := handlers.ID(r)
	if err != nil {
		return web.Fail(err)
	}
	in, err := r.Bind[UpdateInput]()
	if err != nil {
		return web.Fail(err)
	}
	if !services.ValidFileName(in.Name) || in.CategoryID < 0 {
		return handlers.Error(422, "附件名或分类无效")
	}
	var item models.AdminAttachment
	err = db.Transaction(r, func(ctx context.Context) error {
		if err := o.CheckCategory(ctx, in.CategoryID); err != nil {
			return err
		}
		before, err := services.Library(o.Type, o.ID).LockForUpdate().Find(ctx, id)
		if err != nil {
			return err
		}
		item = before
		item.Name, item.CategoryID = in.Name, in.CategoryID
		if err = model.Save(ctx, &item); err != nil {
			return err
		}
		if o.Type != "admin" {
			return nil
		}
		return services.Audit(ctx, r, "attachments", "update", id, before, item)
	})
	if err != nil {
		return web.Fail(err)
	}
	items := []models.AdminAttachment{item}
	if err := services.LoadFiles(r, items); err != nil {
		return web.Fail(err)
	}
	return handlers.OK(items[0])
}

func Destroy(r *web.Request, o services.Owner) *web.Response {
	id, err := handlers.ID(r)
	if err != nil {
		return web.Fail(err)
	}
	return handlers.Result(nil, o.Remove(r, id))
}

func DestroyMany(r *web.Request, o services.Owner) *web.Response {
	ids, err := handlers.RecordIDs(r)
	if err != nil {
		return web.Fail(err)
	}
	// Verify ownership of every selected attachment before removing any references.
	fileIDs, err := services.Library(o.Type, o.ID).WhereIn("id", ids).Pluck[int64](r, "file_id")
	if err != nil {
		return web.Fail(err)
	}
	if len(fileIDs) != len(ids) {
		return handlers.Error(404, "附件不存在")
	}
	if err := o.CheckImageUsage(r, fileIDs...); err != nil {
		return web.Fail(err)
	}
	for _, id := range ids {
		if err := o.Remove(r, id); err != nil {
			return web.Fail(err)
		}
	}
	return handlers.OK(nil)
}

type MoveInput struct {
	IDs        []int64 `json:"ids"`
	CategoryID *int64  `json:"category_id"`
}

func Move(r *web.Request, o services.Owner) *web.Response {
	in, err := r.Bind[MoveInput]()
	if err != nil {
		return web.Fail(err)
	}
	if len(in.IDs) == 0 || len(in.IDs) > 100 {
		return handlers.Error(422, "请指定 1 至 100 条记录")
	}
	if in.CategoryID == nil || *in.CategoryID < 0 {
		return handlers.Error(422, "请选择分类")
	}
	q := services.Library(o.Type, o.ID).WhereIn("id", in.IDs).OrderBy("id")
	err = db.Transaction(r, func(ctx context.Context) error {
		if err := o.CheckCategory(ctx, *in.CategoryID); err != nil {
			return err
		}
		items, err := q.LockForUpdate().Get(ctx)
		if err != nil {
			return err
		}
		if len(items) != len(in.IDs) {
			return web.Errorf(404, "附件不存在")
		}
		for _, before := range items {
			if before.CategoryID == *in.CategoryID {
				continue
			}
			item := before
			item.CategoryID = *in.CategoryID
			if err := model.Save(ctx, &item); err != nil {
				return err
			}
			if o.Type == "admin" {
				if err := services.Audit(ctx, r, "attachments", "update", item.ID, before, item); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return handlers.Result(nil, err)
}

func Download(r *web.Request, o services.Owner) *web.Response {
	id, err := handlers.ID(r)
	if err != nil {
		return web.Fail(err)
	}
	item, err := model.Find[models.AdminAttachment](r, id)
	if err != nil {
		return web.Fail(err)
	}
	userID := o.ID
	allowed := false
	switch {
	case item.OwnerType != o.Type:
		allowed = item.OwnerType == "user" && item.Scope == "library" && o.CanBrowseUserFiles(r)
	case item.Scope == "library":
		allowed = (o.Type == "user" && item.UserID == userID) || (o.Type == "admin" && models.CurrentUser(r).Can("admin.attachments.download"))
	case item.Scope == "personal":
		allowed = item.UserID == userID
	case item.Scope == "avatar":
		allowed = o.Type == "admin"
	case o.Type == "admin" && item.Scope == "message":
		allowed, err = model.Query[models.AdminMessage]().WhereEq("attachment_id", item.ID).WhereGroup(func(q *model.Builder[models.AdminMessage]) *model.Builder[models.AdminMessage] {
			return q.WhereEq("sender_id", userID).OrWhereEq("receiver_id", userID)
		}).Exists(r)
		if err != nil {
			return web.Fail(err)
		}
	}
	if !allowed {
		return handlers.Error(404, "附件不存在")
	}
	f, err := model.Find[models.AdminFile](r, item.FileID)
	if err != nil {
		return web.Fail(err)
	}
	disk, err := services.PrivateDisk(r, f.Disk)
	if err != nil {
		return web.Fail(err)
	}
	return web.DiskDownload(disk, f.Path, item.Name).WithHeader("Content-Type", f.Mime).WithHeader("Cache-Control", "private, no-store")
}

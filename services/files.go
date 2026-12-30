package services

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gabriel-vasile/mimetype"
	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/schedule"
	"go.laravel.com/storage"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/models"
)

const (
	DirectUploadSize = 8 << 20
	UploadPartSize   = 4 << 20
	MaxUploadSize    = 512 << 20
)

// RegisterStorage adds named S3-compatible disks only when configured.
// An explicit host disk always wins. Keep old disks configured after a switch.
func RegisterStorage(r *laravel.Registrar, resources FileResources) {
	env, disks := r.Env(), r.Config().Filesystems.Disks
	for _, name := range []string{"oss", "cos", "qiniu", "upyun"} {
		prefix := "ADMIN_" + strings.ToUpper(name) + "_"
		bucket := env.String(prefix + "BUCKET")
		if bucket == "" || disks[name] != nil {
			continue
		}
		disks[name] = config.S3Disk{
			Bucket:    bucket,
			Region:    env.String(prefix + "REGION"),
			Endpoint:  env.Require(prefix + "ENDPOINT"),
			PathStyle: env.Bool(prefix + "PATH_STYLE"),
			Credentials: config.AWSCredentials{
				AccessKeyID:     env.Require(prefix + "ACCESS_KEY_ID"),
				SecretAccessKey: env.Require(prefix + "SECRET_ACCESS_KEY"),
				SessionToken:    env.String(prefix + "SESSION_TOKEN"),
			},
		}
	}
	resources.hours = env.Int("ADMIN_FILE_REVIEW_HOURS", 24)
	r.Services(&resources)
	at := env.String("ADMIN_FILE_SCAN_AT", "03:00")
	r.Schedule(func(_ context.Context, s *schedule.Schedule) {
		s.Call("admin:files-scan", func(ctx context.Context) error {
			_, err := ScanFiles(ctx)
			return err
		}).DailyAt(at).WithoutOverlapping().OnOneRunner()
		s.Call("admin:upload-parts-prune", func(ctx context.Context) error {
			return pruneUploadParts(ctx, date.Now(ctx).Add(-24*time.Hour))
		}).Hourly().WithoutOverlapping().OnOneRunner()
	})
}

// Owner must be built by the authenticated route, never from request input.
type Owner struct {
	Type         string
	ID           int64
	MaxSize      int64
	MimeTypes    []string
	MaxPreflight int
}

func (o Owner) valid() bool { return (o.Type == "admin" || o.Type == "user") && o.ID > 0 }

func (o Owner) permitsSize(size int64) bool {
	return size > 0 && size <= MaxUploadSize && (o.MaxSize == 0 || size <= o.MaxSize)
}

func (o Owner) PreflightLimit() int {
	if o.MaxPreflight > 0 {
		return min(o.MaxPreflight, 50)
	}
	return 50
}

type FileInfo struct {
	sharedFileID int64
	Name         string `json:"name"`
	SHA256       string `json:"sha256"`
	Size         int64  `json:"size"`
	CategoryID   *int64 `json:"category_id,omitempty"`
	Scope        string `json:"scope,omitempty"`
}

var errSHA256Mismatch = web.Errorf(422, "文件大小或摘要不一致")

var sha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func ValidFileName(name string) bool {
	return strings.TrimSpace(name) != "" && utf8.RuneCountInString(name) <= 200 && !strings.ContainsAny(name, "/\\") && !strings.ContainsFunc(name, unicode.IsControl) && name != "." && name != ".."
}

func (o Owner) permits(in FileInfo) bool {
	return o.valid() && o.permitsSize(in.Size) && sha256Pattern.MatchString(in.SHA256) && ValidFileName(in.Name)
}

func (o Owner) checkUpload(ctx context.Context, in FileInfo) error {
	if in.CategoryID != nil && *in.CategoryID < 0 {
		return web.Errorf(422, "附件分类无效")
	}
	if in.Scope == "personal" && o.Type == "admin" && in.CategoryID == nil {
		return nil
	}
	if in.Scope != "" && in.Scope != "library" {
		return web.Errorf(422, "附件范围无效")
	}
	if o.Type == "admin" {
		if u := models.CurrentUser(ctx); u == nil || !u.Can("admin.attachments.store") {
			return web.Errorf(403, "无权上传附件")
		}
	}
	return nil
}

// 后台按全局库共享，前台始终按认证用户隔离。
func (o Owner) attachments(scope string) *model.Builder[models.AdminAttachment] {
	q := model.Query[models.AdminAttachment]().WhereEq("owner_type", o.Type).WhereEq("scope", scope)
	if o.Type == "admin" && scope == "library" {
		return q
	}
	return q.WhereEq("user_id", o.ID)
}

func Library(kind string, userID int64) *model.Builder[models.AdminAttachment] {
	return Owner{Type: kind, ID: userID}.attachments("library")
}

func (o Owner) CanBrowseUserFiles(ctx context.Context) bool {
	if o.Type != "admin" {
		return false
	}
	me := models.CurrentUser(ctx)
	return me.CanAll("admin.attachments.index") && me.CanAll("admin.attachments.download")
}

// Pickers and edits stay in the owner's library. Management and sharing use the same data scope.
func (o Owner) BrowseLibrary(r *web.Request) *model.Builder[models.AdminAttachment] {
	if r.URL.Query().Get("all") == "true" {
		return o.ManagedLibrary(r)
	}
	return o.attachments("library")
}

// CategorizedLibrary 只在后台按文件类型展示用户附件，不读取用户私人分类。
func (o Owner) CategorizedLibrary(r *web.Request) *db.Query {
	q := o.BrowseLibrary(r)
	if o.Type != "admin" || r.URL.Query().Get("all") != "true" {
		return q.Select()
	}
	rows := q.Select("id", "file_id", "name", "user_id", "owner_type", "scope", "resource_table", "resource_id", "created_at", "updated_at").
		LeftJoin("admin_files", "admin_files.id", "=", "admin_attachments.file_id").
		LeftJoinOn("admin_attachment_categories as c", func(on *db.Query) *db.Query {
			return on.WhereEq("admin_attachments.owner_type", "user").WhereEq("c.owner_type", "admin").
				WhereRaw("c.code = " + models.AttachmentCategorySQL)
		}).
		SelectRaw("CASE WHEN admin_attachments.owner_type = 'user' THEN COALESCE(c.id, 0) ELSE admin_attachments.category_id END AS category_id")
	return db.TableSub(rows, "admin_attachments")
}

func (o Owner) ManagedLibrary(ctx context.Context) *model.Builder[models.AdminAttachment] {
	if o.CanBrowseUserFiles(ctx) {
		return model.Query[models.AdminAttachment]().WhereEq("scope", "library").WhereIn("owner_type", []string{"admin", "user"})
	}
	return o.attachments("library")
}

func uploadSource(ctx context.Context, userID, id int64) (models.AdminAttachment, error) {
	q := model.Query[models.AdminAttachment]().WhereEq("owner_type", "admin")
	if me := models.CurrentUser(ctx); me != nil && me.Can("admin.attachments.download") {
		q = q.WhereGroup(func(b *model.Builder[models.AdminAttachment]) *model.Builder[models.AdminAttachment] {
			return b.WhereEq("scope", "personal").WhereEq("user_id", userID).OrWhereEq("scope", "library")
		})
	} else {
		q = q.WhereIn("scope", []string{"personal", "library"}).WhereEq("user_id", userID)
	}
	return q.LockForUpdate().Find(ctx, id)
}

func (o Owner) Categories() *model.Builder[models.AdminAttachmentCategory] {
	q := model.Query[models.AdminAttachmentCategory]().WhereEq("owner_type", o.Type)
	if o.Type == "admin" {
		return q
	}
	return q.WhereEq("user_id", o.ID)
}

func (o Owner) CheckCategory(ctx context.Context, id int64) error {
	if id == 0 {
		return nil
	}
	_, err := o.Categories().LockForUpdate().Find(ctx, id)
	return err
}

func (o Owner) uploadCategory(ctx context.Context, in FileInfo, mime string) (int64, error) {
	if in.CategoryID != nil {
		return *in.CategoryID, o.CheckCategory(ctx, *in.CategoryID)
	}
	if o.Type != "admin" || in.Scope == "personal" {
		return 0, nil
	}
	category, err := o.Categories().WhereEq("code", models.AttachmentCategoryCode(mime, in.Name)).LockForUpdate().First(ctx)
	if db.IsNotFound(err) {
		return 0, nil
	}
	return category.ID, err
}

func PrivateDisk(ctx context.Context, name string) (*storage.Disk, error) {
	if strings.HasPrefix(name, "admin-") && slices.Contains(cloudDrivers, strings.TrimPrefix(name, "admin-")) {
		return configuredDisk(ctx, name)
	}
	cfg, ok := config.From(ctx).Filesystems.Disks[name]
	if !ok {
		return nil, fmt.Errorf("附件磁盘 %q 未配置", name)
	}
	switch d := cfg.(type) {
	case config.LocalDisk:
		if d.Public {
			return nil, errors.New("私有附件不能使用公开磁盘")
		}
	case config.CloudDisk:
		if d.URL != "" {
			return nil, errors.New("私有附件不能使用公开磁盘")
		}
	case config.ReadThroughDisk:
		for _, source := range []string{d.Primary, d.Fallback} {
			if _, err := PrivateDisk(ctx, source); err != nil {
				return nil, err
			}
		}
	}
	return storage.From(ctx).Disk(name), nil
}

func fillFile(a *models.AdminAttachment, f models.AdminFile) {
	a.SHA256 = f.SHA256
	a.Width, a.Height = f.Width, f.Height
	a.Size = f.Size
	a.Mime = f.Mime
	a.Disk = f.Disk
	prefix := "/admin"
	if a.OwnerType == "user" {
		prefix = "/api"
	}
	a.URL = fmt.Sprintf("%s/attachments/%d/download", prefix, a.ID)
}

func LoadFiles(ctx context.Context, items []models.AdminAttachment) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(items))
	for _, a := range items {
		ids = append(ids, a.FileID)
	}
	files, err := db.Table("admin_files").WhereIn("id", ids).Select("id", "sha256", "width", "height", "size", "mime", "disk").Get[models.AdminFile](ctx)
	if err != nil {
		return err
	}
	byID := make(map[int64]models.AdminFile, len(files))
	for _, f := range files {
		byID[f.ID] = f
	}
	for i, a := range items {
		fillFile(&items[i], byID[a.FileID])
	}
	return nil
}

// Each reference mutation and garbage collection for the same checksum shares
// the same lock. The unique index prevents duplicate inserts.
func withFile(ctx context.Context, checksum string, fn func(context.Context) error) error {
	return cache.Lock(LockFile+checksum, 10*time.Minute).BlockRun(ctx, 10*time.Second, fn)
}

var safeExtension = regexp.MustCompile(`^\.[a-z0-9]{1,16}$`)

func fileExtension(kind *mimetype.MIME, name string) string {
	detected := kind.Extension()
	ext := strings.ToLower(path.Ext(name))
	switch detected {
	case ".txt":
		switch ext {
		case ".md", ".markdown", ".csv", ".tsv", ".log", ".sql", ".yaml", ".yml":
			return ext
		}
	case "":
		if safeExtension.MatchString(ext) {
			return ext
		}
		return ".bin"
	}
	return detected
}

// StoreUpload computes the checksum from the uploaded bytes even when the
// browser already supplied one.
func (o Owner) StoreUpload(ctx context.Context, in FileInfo, file *os.File) (*models.AdminAttachment, error) {
	if err := o.checkUpload(ctx, in); err != nil {
		return nil, err
	}
	if file == nil {
		return nil, web.Errorf(422, "缺少附件")
	}
	sum := sha256.New()
	size, err := io.Copy(sum, io.NewSectionReader(file, 0, MaxUploadSize+1))
	if err != nil {
		return nil, err
	}
	checksum := hex.EncodeToString(sum.Sum(nil))
	if (in.SHA256 != "" && in.SHA256 != checksum) || in.Size != size {
		return nil, errSHA256Mismatch
	}
	in.SHA256 = checksum
	if !o.permits(in) {
		return nil, web.Errorf(422, "附件名或大小无效")
	}
	return o.reference(ctx, in, file)
}

// Reuse returns nil for both a missing object and one owned by another user.
func (o Owner) Reuse(ctx context.Context, in FileInfo) (*models.AdminAttachment, error) {
	if err := o.checkUpload(ctx, in); err != nil {
		return nil, err
	}
	if !o.permits(in) {
		return nil, web.Errorf(422, "附件元数据无效")
	}
	return o.reference(ctx, in, nil)
}

func (o Owner) reference(ctx context.Context, in FileInfo, file *os.File) (*models.AdminAttachment, error) {
	r, _ := ctx.(*web.Request)
	var result *models.AdminAttachment
	err := withFile(ctx, in.SHA256, func(ctx context.Context) error {
		scope := in.Scope
		if scope == "" {
			scope = "library"
		}
		f, err := model.Query[models.AdminFile]().WhereEq("sha256", in.SHA256).First(ctx)
		missing := db.IsNotFound(err)
		if err != nil && !missing {
			return err
		}
		var existing models.AdminAttachment
		if !missing {
			existing, err = o.attachments(scope).WhereEq("file_id", f.ID).First(ctx)
			if err != nil && !db.IsNotFound(err) {
				return err
			}
		}
		if existing.ID == 0 && file == nil && (missing || in.sharedFileID != f.ID) {
			return nil
		}
		if missing {
			now := date.Now(ctx).Unix()
			kind, err := mimetype.DetectReader(io.NewSectionReader(file, 0, in.Size))
			if err != nil {
				return err
			}
			diskName, err := DefaultDisk(ctx)
			if err != nil {
				return err
			}
			f = models.AdminFile{
				SHA256: in.SHA256, Size: in.Size, Disk: diskName, Mime: kind.String(),
				Path:      "admin/files/" + in.SHA256[:2] + "/" + in.SHA256,
				CreatedAt: now, UnreferencedAt: now,
			}
			if _, local := config.From(ctx).Filesystems.Disks[diskName].(config.LocalDisk); local {
				f.Path += fileExtension(kind, in.Name)
			}
		}
		mime, _, _ := strings.Cut(f.Mime, ";")
		if len(o.MimeTypes) > 0 && !slices.Contains(o.MimeTypes, mime) {
			return web.Errorf(422, "不允许上传此类型的文件")
		}
		if f.Size != in.Size {
			if file == nil {
				return nil
			}
			return web.Errorf(409, "相同摘要的文件大小不一致")
		}
		disk, err := PrivateDisk(ctx, f.Disk)
		if err != nil {
			return err
		}
		if missing {
			// Incomplete writes remain visible for review.
			if strings.HasPrefix(mime, "image/") {
				if err := prepareImage(ctx, disk, &f, file); err != nil {
					return err
				}
			}
			if err := model.Create(ctx, &f); err != nil {
				return err
			}
		}
		size, err := disk.Size(ctx, f.Path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err != nil || size != f.Size {
			if file == nil {
				return nil
			}
			if _, err := file.Seek(0, io.SeekStart); err != nil {
				return err
			}
			if err := disk.WriteStream(ctx, f.Path, file); err != nil {
				return err
			}
		}
		if existing.ID != 0 {
			if scope == "personal" {
				if err := model.Update(ctx, &existing, db.Values{"updated_at": date.Now(ctx).Unix()}); err != nil {
					return err
				}
			}
			existing.Reused = true
			fillFile(&existing, f)
			result = &existing
			return nil
		}
		return db.Transaction(ctx, func(ctx context.Context) error {
			categoryID, err := o.uploadCategory(ctx, in, mime)
			if err != nil {
				return err
			}
			if f.UnreferencedAt != 0 {
				if _, err := model.Query[models.AdminFile]().WhereEq("id", f.ID).Update(ctx, db.Values{"unreferenced_at": 0}); err != nil {
					return err
				}
			}
			row := models.AdminAttachment{FileID: f.ID, Name: in.Name, OwnerType: o.Type, UserID: o.ID, Scope: scope, CategoryID: categoryID}
			if err := model.Create(ctx, &row); err != nil {
				return err
			}
			fillFile(&row, f)
			result = &row
			if r != nil && o.Type == "admin" {
				return Audit(ctx, r, "attachments", "store", row.ID, nil, row)
			}
			return nil
		})
	})
	return result, err
}

func (o Owner) fileSHA256(ctx context.Context, scope string, id int64) (string, error) {
	ref := o.attachments(scope).WhereEq("id", id).Select("file_id")
	return db.Table("admin_files").WhereIn("id", ref).Value[string](ctx, "sha256")
}

func (o Owner) Remove(ctx context.Context, id int64) error {
	r, _ := ctx.(*web.Request)
	checksum, err := o.fileSHA256(ctx, "library", id)
	if err != nil {
		return err
	}
	return withFile(ctx, checksum, func(ctx context.Context) error {
		return db.Transaction(ctx, func(ctx context.Context) error {
			current, err := o.attachments("library").LockForUpdate().Find(ctx, id)
			if err != nil {
				return err
			}
			if _, err := db.Table("admin_attachment_shares").WhereEq("attachment_id", id).Delete(ctx); err != nil {
				return err
			}
			if err := removeReference(ctx, &current); err != nil {
				return err
			}
			if r != nil && o.Type == "admin" {
				if err := Audit(ctx, r, "attachments", "destroy", id, current, nil); err != nil {
					return err
				}
			}
			return nil
		})
	})
}

func orphanFiles() *model.Builder[models.AdminFile] {
	return model.Query[models.AdminFile]().WhereNotExists(db.Table("admin_attachments").WhereColumn("admin_attachments.file_id", "=", "admin_files.id"))
}

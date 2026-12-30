package services

import (
	"context"
	"crypto/rand"
	"regexp"
	"slices"
	"strings"

	"github.com/gabriel-vasile/mimetype"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/models"
)

var publicFileName = regexp.MustCompile(`^[A-Z2-7]{26}\.[a-z0-9]{1,16}$`)

func SetAttachmentShare(r *web.Request, id int64, public bool) (string, error) {
	owner := Owner{Type: "admin", ID: models.CurrentUser(r).ID}
	var name string
	err := db.Transaction(r, func(ctx context.Context) error {
		item, err := owner.ManagedLibrary(r).LockForUpdate().Find(ctx, id)
		if err != nil {
			return err
		}
		shares := db.Table("admin_attachment_shares").WhereEq("attachment_id", id)
		name, err = shares.Value[string](ctx, "name")
		if err != nil && !db.IsNotFound(err) {
			return err
		}
		if (name != "") == public {
			return nil
		}
		if public {
			file, err := model.Find[models.AdminFile](ctx, item.FileID)
			if err != nil {
				return err
			}
			ext := ".bin"
			if kind := mimetype.Lookup(file.Mime); kind != nil {
				ext = fileExtension(kind, item.Name)
			}
			name = rand.Text() + ext
			if err := db.Table("admin_attachment_shares").Insert(ctx, db.Values{
				"attachment_id": id, "name": name, "created_at": date.Now(ctx).Unix(),
			}); err != nil {
				return err
			}
		} else if _, err := shares.Delete(ctx); err != nil {
			return err
		}
		return Audit(ctx, r, "attachments", "share", id, db.Values{"shared": !public}, db.Values{"shared": public})
	})
	return name, err
}

func SharedAttachment(ctx context.Context, name string) (models.AdminAttachment, error) {
	if !publicFileName.MatchString(name) {
		return models.AdminAttachment{}, web.Errorf(404, "附件不存在")
	}
	share := db.Table("admin_attachment_shares").WhereEq("name", name).Select("attachment_id")
	return model.Query[models.AdminAttachment]().WhereEq("scope", "library").WhereIn("id", share).First(ctx)
}

func (o Owner) ResolveShare(ctx context.Context, path string, in FileInfo) (*models.AdminAttachment, error) {
	name, ok := strings.CutPrefix(path, "/media/")
	if !ok {
		return nil, web.Errorf(404, "附件不存在")
	}
	item, err := SharedAttachment(ctx, name)
	if db.IsNotFound(err) {
		return nil, web.Errorf(404, "公开地址已失效")
	}
	if err != nil {
		return nil, err
	}
	file, err := model.Find[models.AdminFile](ctx, item.FileID)
	if err != nil {
		return nil, err
	}
	if !o.permitsSize(file.Size) || o.Type == "user" && !slices.Contains(ImageTypes, file.Mime) {
		return nil, web.Errorf(404, "附件不存在")
	}
	if o.Type == "admin" && in.Scope == "" {
		if me := models.CurrentUser(ctx); item.OwnerType == "admin" && me != nil && me.Can("admin.attachments.download") {
			fillFile(&item, file)
			item.Shared = true
			return &item, nil
		}
		in.Scope = "personal"
	}
	if err := o.checkUpload(ctx, in); err != nil {
		return nil, err
	}
	in.sharedFileID, in.Name, in.SHA256, in.Size = file.ID, item.Name, file.SHA256, file.Size
	ref, err := o.reference(ctx, in, nil)
	if err == nil && ref == nil {
		return nil, web.Errorf(404, "附件不存在")
	}
	return ref, err
}

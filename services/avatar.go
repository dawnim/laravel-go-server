package services

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/models"
)

// ValidImageURL applies to manually entered logos and avatars. Private files
// must be selected by their attachment ID so we can verify ownership.
func ValidImageURL(raw string) bool {
	if raw == "" {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil || strings.Contains(raw, "\\") || strings.HasPrefix(raw, "//") {
		return false
	}
	if u.IsAbs() {
		return u.Scheme == "https" && u.Host != ""
	}
	return strings.HasPrefix(raw, "/") && !strings.HasPrefix(path.Clean(u.Path), "/admin/attachments/")
}

// imageSource checks the operator's access, independently of the account
// receiving the avatar or the site using the logo.
func imageSource(ctx context.Context, attachmentID int64) (models.AdminFile, error) {
	me := models.CurrentUser(ctx)
	if me == nil {
		return models.AdminFile{}, web.Errorf(401, "未登录")
	}
	source, err := uploadSource(ctx, me.ID, attachmentID)
	if err != nil {
		return models.AdminFile{}, err
	}
	file, err := model.Find[models.AdminFile](ctx, source.FileID)
	if err != nil {
		return file, err
	}
	if !slices.Contains([]string{"image/png", "image/jpeg", "image/webp", "image/gif", "image/avif"}, file.Mime) || file.Size > 2<<20 {
		return models.AdminFile{}, web.Errorf(422, "请选择 2 MiB 以内的常规图片")
	}
	return file, nil
}

func SetAvatar(ctx context.Context, user *models.AdminUser, raw string, attachmentID int64) error {
	return setImage(ctx, "avatar", user.ID, &user.Avatar, raw, attachmentID)
}

func SetLogo(ctx context.Context, site *SiteSettings, raw string, attachmentID int64) error {
	return setImage(ctx, "logo", 0, &site.Logo, raw, attachmentID)
}

// 在业务事务内切换引用。共享原件不跟随头像或图标一起删除。
func setImage(ctx context.Context, scope string, userID int64, current *string, raw string, attachmentID int64) error {
	if attachmentID == 0 && raw == *current {
		return nil
	}
	if attachmentID < 0 || attachmentID == 0 && (len(raw) > 255 || !ValidImageURL(raw) || scope == "logo" && strings.HasPrefix(raw, "/admin/site/logo")) {
		return web.Errorf(422, "图标地址须为站内路径或 HTTPS 地址")
	}
	if *current != "" {
		if err := ClearImage(ctx, scope, userID); err != nil {
			return err
		}
	}
	if attachmentID == 0 {
		*current = raw
		return nil
	}
	file, err := imageSource(ctx, attachmentID)
	if err != nil {
		return err
	}
	ref := models.AdminAttachment{FileID: file.ID, Name: scope, OwnerType: "admin", UserID: userID, Scope: scope}
	if err := model.Create(ctx, &ref); err != nil {
		return err
	}
	if scope == "logo" {
		*current = fmt.Sprintf("/admin/site/logo?v=%d", ref.ID)
	} else {
		*current = fmt.Sprintf("/admin/attachments/%d/download", ref.ID)
	}
	return nil
}

func ClearImage(ctx context.Context, scope string, userID int64) error {
	refs, err := model.Query[models.AdminAttachment]().WhereEq("owner_type", "admin").WhereEq("scope", scope).WhereEq("user_id", userID).Get(ctx)
	if err != nil {
		return err
	}
	for _, ref := range refs {
		if err := model.Delete(ctx, &ref); err != nil {
			return err
		}
		if _, err := orphanFiles().WhereEq("id", ref.FileID).Update(ctx, db.Values{"unreferenced_at": date.Now(ctx).Unix()}); err != nil {
			return err
		}
	}
	return nil
}

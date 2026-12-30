package services

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"
	"golang.org/x/net/html"

	"github.com/dawnim/laravel-go-server/models"
)

var adminImagePath = regexp.MustCompile(`^/admin/attachments/([1-9][0-9]*)/download$`)

func settingID(ctx context.Context, key string) (int64, error) {
	row, _, err := model.FirstOrCreate[models.AdminSetting](ctx, db.Values{"key": key}, db.Values{"val": db.NewJSON(map[string]any{})})
	return row.ID, err
}

// Only image sources are rewritten. Ordinary links and text survive unchanged.
func mapSettingImages(data map[string]any, fields map[string]string, replace func(string) (string, error)) error {
	for field, kind := range fields {
		text, _ := data[field].(string)
		if text == "" {
			continue
		}
		if kind == "image" {
			url, err := replace(text)
			if err != nil {
				return err
			}
			data[field] = url
			continue
		}
		var out strings.Builder
		z := html.NewTokenizer(strings.NewReader(text))
		for tok := z.Next(); tok != html.ErrorToken; tok = z.Next() {
			if tok != html.StartTagToken && tok != html.SelfClosingTagToken {
				out.Write(z.Raw())
				continue
			}
			raw := string(z.Raw())
			tag := z.Token()
			if tag.Data != "img" {
				out.WriteString(raw)
				continue
			}
			for i, attr := range tag.Attr {
				if attr.Key != "src" {
					continue
				}
				src, err := replace(attr.Val)
				if err != nil {
					return err
				}
				tag.Attr[i].Val = src
			}
			out.WriteString(tag.String())
		}
		data[field] = out.String()
	}
	return nil
}

// A settings group retains one independent reference per file, even if a
// picture occurs both in a field and several times in its rich text.
func syncSettingImages(ctx context.Context, group string, data map[string]any, fields map[string]string) error {
	groupID, err := settingID(ctx, group)
	if err != nil {
		return err
	}
	refs, err := model.Query[models.AdminAttachment]().WhereEq("resource_table", "admin_settings").
		WhereEq("resource_id", groupID).WhereEq("scope", "setting_image").LockForUpdate().Get(ctx)
	if err != nil {
		return err
	}
	byFile := make(map[int64]int64)
	bySource := make(map[int64]int64)
	for _, ref := range refs {
		byFile[ref.FileID], bySource[ref.ID] = ref.ID, ref.ID
	}
	keep := make(map[int64]bool)
	err = mapSettingImages(data, fields, func(raw string) (string, error) {
		if ValidImageURL(raw) {
			return raw, nil
		}
		match := adminImagePath.FindStringSubmatch(raw)
		if match == nil {
			return "", web.Errorf(422, "请先上传或导入图片")
		}
		id, err := strconv.ParseInt(match[1], 10, 64)
		if err != nil {
			return "", web.Errorf(422, "图片地址无效")
		}
		if bySource[id] == 0 {
			file, err := imageSource(ctx, id, 0)
			if err != nil {
				return "", err
			}
			if byFile[file.ID] == 0 {
				ref := models.AdminAttachment{
					FileID: file.ID, Name: group, OwnerType: "admin", Scope: "setting_image",
					ResourceTable: "admin_settings", ResourceID: groupID,
				}
				if err := model.Create(ctx, &ref); err != nil {
					return "", err
				}
				byFile[file.ID] = ref.ID
			}
			bySource[id] = byFile[file.ID]
		}
		keep[bySource[id]] = true
		return fmt.Sprintf("/admin/attachments/%d/download", bySource[id]), nil
	})
	if err != nil {
		return err
	}
	for _, ref := range refs {
		if !keep[ref.ID] {
			if err := removeReference(ctx, &ref); err != nil {
				return err
			}
		}
	}
	return nil
}

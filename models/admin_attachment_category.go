package models

import (
	"fmt"
	"path"
	"slices"
	"strings"
)

type AdminAttachmentCategory struct {
	ID        int64  `json:"id"`
	OwnerType string `json:"-"`
	UserID    int64  `json:"-"`
	Name      string `json:"name"`
	Code      string `json:"code,omitempty"`
	ParentID  int64  `json:"parent_id"`
	Sort      int    `json:"sort"`
	Count     int    `db:"-" json:"count"`
	Timestamps
}

func (AdminAttachmentCategory) TableName() string { return "admin_attachment_categories" }

// 上传入库与后台只读浏览共用相同的判定顺序。
var categoryRules = []struct {
	code        string
	mimes, exts []string
}{
	{code: "image", mimes: []string{"image/"}},
	{code: "audio", mimes: []string{"audio/"}},
	{code: "video", mimes: []string{"video/"}},
	{code: "document", exts: []string{".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".pdf", ".csv", ".txt", ".md", ".rtf", ".odt"}},
	{code: "archive", exts: []string{".zip", ".tar", ".gz", ".bz2", ".7z", ".rar", ".xz", ".tgz"}},
	{code: "video", exts: []string{".mov", ".mkv", ".avi", ".mp4", ".webm", ".m4v"}},
	{code: "audio", exts: []string{".aac", ".flac", ".ogg", ".m4a", ".wav", ".mp3"}},
	{code: "document", mimes: []string{"application/pdf", "text/plain", "text/csv"}},
	{code: "archive", mimes: []string{"application/zip", "application/x-gzip", "application/x-rar-compressed"}},
}

func AttachmentCategoryCode(mime, name string) string {
	ext := strings.ToLower(path.Ext(name))
	for _, rule := range categoryRules {
		for _, prefix := range rule.mimes {
			if strings.HasPrefix(mime, prefix) {
				return rule.code
			}
		}
		if slices.Contains(rule.exts, ext) {
			return rule.code
		}
	}
	return "other"
}

var AttachmentCategorySQL = func() string {
	var expr strings.Builder
	expr.WriteString("CASE")
	for _, rule := range categoryRules {
		for _, prefix := range rule.mimes {
			fmt.Fprintf(&expr, " WHEN admin_files.mime LIKE '%s%%' THEN '%s'", prefix, rule.code)
		}
		for _, ext := range rule.exts {
			fmt.Fprintf(&expr, " WHEN LOWER(admin_attachments.name) LIKE '%%%s' THEN '%s'", ext, rule.code)
		}
	}
	return expr.String() + " ELSE 'other' END"
}()

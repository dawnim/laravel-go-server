package models

import (
	"path"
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

func AttachmentCategoryCode(mime, name string) string {
	mime, _, _ = strings.Cut(mime, ";")
	kind, _, _ := strings.Cut(mime, "/")
	switch kind {
	case "image", "audio", "video":
		return kind
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".pdf", ".csv", ".txt", ".md", ".rtf", ".odt":
		return "document"
	case ".zip", ".tar", ".gz", ".bz2", ".7z", ".rar", ".xz", ".tgz":
		return "archive"
	case ".mov", ".mkv", ".avi", ".mp4", ".webm", ".m4v":
		return "video"
	case ".aac", ".flac", ".ogg", ".m4a", ".wav", ".mp3":
		return "audio"
	}
	switch mime {
	case "application/pdf", "text/plain", "text/csv":
		return "document"
	case "application/zip", "application/x-gzip", "application/x-rar-compressed":
		return "archive"
	}
	return "other"
}

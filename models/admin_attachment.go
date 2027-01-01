package models

type AdminAttachment struct {
	ID             int64  `json:"id"`
	FileID         int64  `json:"file_id"`
	SHA256         string `db:"-" json:"sha256"`
	UploaderName   string `db:"-" json:"uploader_name,omitempty"`
	Name           string `json:"name"`
	UserID         int64  `json:"user_id,omitzero"`
	OwnerType      string `json:"owner_type"`
	ResourceTable  string `json:"resource_table,omitempty"`
	ResourceID     int64  `json:"resource_id,omitzero"`
	ReferenceCount int64  `db:"-" json:"reference_count"`
	Scope          string `json:"scope"`
	CategoryID     int64  `json:"category_id"`
	Width          int    `db:"-" json:"width,omitempty"`
	Height         int    `db:"-" json:"height,omitempty"`
	Size           int64  `db:"-" json:"size"`
	Mime           string `db:"-" json:"mime"`
	Disk           string `db:"-" json:"disk"`
	URL            string `db:"-" json:"url"`
	Reused         bool   `db:"-" json:"reused,omitempty"`
	Shared         bool   `db:"-" json:"shared,omitempty"`
	Timestamps
}

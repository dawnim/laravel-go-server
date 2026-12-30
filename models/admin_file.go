package models

type AdminFile struct {
	ID             int64  `json:"id"`
	SHA256         string `db:"sha256" json:"sha256"`
	Width          int    `json:"width"`
	Height         int    `json:"height"`
	Thumbnail      string `json:"-"`
	Path           string `json:"path"`
	Disk           string `json:"disk"`
	Size           int64  `json:"size"`
	Mime           string `json:"mime"`
	CreatedAt      int64  `json:"created_at"`
	RetainedAt     int64  `json:"retained_at"`
	UnreferencedAt int64  `json:"unreferenced_at"`
}

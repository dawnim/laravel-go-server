package models

type AdminNotification struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Path      string `json:"path"`
	ReadAt    int64  `json:"read_at"`
	CreatedAt int64  `json:"created_at"`
}

package models

type AdminLoginLog struct {
	ID         int64  `json:"id"`
	UserID     int64  `json:"user_id"`
	Username   string `json:"username"`
	IP         string `json:"ip"`
	IPLocation string `db:"-" json:"ip_location"`
	UserAgent  string `json:"user_agent"`
	Status     int    `json:"status"`
	Message    string `json:"message"`
	CreatedAt  int64  `json:"created_at"`
}

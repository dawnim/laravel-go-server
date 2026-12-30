package models

import "go.laravel.com/db"

type AdminOperationSummary struct {
	Route      string `json:"route"`
	ID         int64  `json:"id"`
	UserID     int64  `json:"user_id"`
	Username   string `json:"username"`
	IP         string `json:"ip"`
	IPLocation string `db:"-" json:"ip_location"`
	Action     string `json:"action"`
	Resource   string `json:"resource"`
	ResourceID int64  `json:"resource_id"`
	Message    string `json:"message"`
	Status     int    `json:"status"`
	CreatedAt  int64  `json:"created_at"`
}

func (AdminOperationSummary) TableName() string { return "admin_operation_logs" }

type AdminOperationLog struct {
	AdminOperationSummary
	UserAgent string       `json:"user_agent"`
	Before    db.JSON[any] `json:"before"`
	After     db.JSON[any] `json:"after"`
}

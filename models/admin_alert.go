package models

import "go.laravel.com/db"

type AdminAlert struct {
	ID        int64            `json:"id"`
	Rule      string           `json:"rule"`
	Subject   string           `json:"subject"`
	Level     string           `json:"level"`
	Summary   string           `json:"summary"`
	Evidence  db.JSON[[]int64] `json:"evidence"`
	Hits      int              `json:"hits"`
	StartedAt int64            `json:"started_at"`
	CreatedAt int64            `json:"created_at"`
	Status    int              `json:"status"`
}

type AdminAlertAction struct {
	ID        int64  `json:"id"`
	AlertID   int64  `json:"alert_id"`
	UserID    int64  `json:"user_id"`
	Username  string `json:"username"`
	Status    int    `json:"status"`
	Remark    string `json:"remark"`
	CreatedAt int64  `json:"created_at"`
}

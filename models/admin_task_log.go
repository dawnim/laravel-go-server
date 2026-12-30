package models

type AdminTaskLog struct {
	ID         int64  `json:"id"`
	TaskID     int64  `json:"task_id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Code       int    `json:"code"`
	DurationMs int64  `json:"duration_ms"`
	Error      string `json:"error"`
	CreatedAt  int64  `json:"created_at"`
	StartedAt  int64  `json:"started_at"`
}

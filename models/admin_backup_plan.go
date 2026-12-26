package models

type AdminBackupPlan struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Connection string `json:"connection"`
	Disk       string `json:"disk"`
	Time       string `json:"time"`
	Timezone   string `json:"timezone"`
	Daily      int    `json:"daily"`
	Weekly     int    `json:"weekly"`
	Enabled    bool   `json:"enabled"`
	NextAt     int64  `json:"next_at"`
	Timestamps
}

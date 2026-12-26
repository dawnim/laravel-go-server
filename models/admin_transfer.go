package models

import "go.laravel.com/db"

type TransferFilters struct {
	Keyword string `json:"keyword"`
	Name    string `json:"name"`
	Code    string `json:"code"`
	Status  int    `json:"status"`
}

type AdminTransfer struct {
	ID        int64                    `json:"id"`
	UserID    int64                    `json:"user_id"`
	Kind      string                   `json:"kind"`
	Resource  string                   `json:"resource"`
	Format    string                   `json:"format"`
	Name      string                   `json:"name"`
	Filters   db.JSON[TransferFilters] `json:"filters"`
	Disk      string                   `json:"-"`
	Path      string                   `json:"-"`
	Status    string                   `json:"status"`
	Progress  int                      `json:"progress"`
	Count     int                      `json:"count"`
	Error     string                   `json:"error"`
	ExpiresAt int64                    `json:"expires_at"`
	Timestamps
}

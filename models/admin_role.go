package models

import "go.laravel.com/db"

type AdminRole struct {
	ReadOnly      bool              `db:"-" json:"read_only,omitempty"`
	Level         int               `json:"level"`
	ID            int64             `json:"id"`
	Name          string            `json:"name"`
	Code          string            `json:"code"`
	Scope         string            `json:"scope"`
	DepartmentIDs db.JSON[[]int64]  `db:"department_ids" json:"department_ids"`
	Permissions   db.JSON[[]string] `json:"permissions"`
	Sort          int               `json:"sort"`
	Status        int               `json:"status"`
	Remark        string            `json:"remark"`
	Timestamps
}

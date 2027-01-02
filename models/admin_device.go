package models

type AdminDevice struct {
	ID              int64  `json:"id"`
	DeviceKey       string `json:"-"`
	Platform        string `json:"platform"`
	Manufacturer    string `json:"manufacturer"`
	Model           string `json:"model"`
	OSVersion       string `db:"os_version" json:"os_version"`
	AppVersion      string `json:"app_version"`
	ResourceVersion string `json:"resource_version"`
	FirstVersion    string `json:"first_version"`
	Channel         string `json:"channel"`
	Language        string `json:"language"`
	Timezone        string `json:"timezone"`
	FirstRegion     string `json:"first_region"`
	LastRegion      string `json:"last_region"`
	ActivatedAt     int64  `json:"activated_at"`
	LastActiveAt    int64  `json:"last_active_at"`
}

type AdminDeviceUser struct {
	ID           int64 `json:"-"`
	DeviceID     int64 `json:"device_id"`
	UserID       int64 `json:"-"`
	LoginCount   int64 `json:"login_count"`
	FirstLoginAt int64 `json:"first_login_at"`
	LastLoginAt  int64 `json:"last_login_at"`
}

type AdminClientError struct {
	ID              int64  `json:"id"`
	DeviceID        int64  `json:"device_id"`
	ActiveDate      string `json:"active_date"`
	AppVersion      string `json:"app_version"`
	ResourceVersion string `json:"resource_version"`
	ErrorCode       string `json:"error_code"`
	Occurrences     int64  `json:"occurrences"`
	LastAt          int64  `json:"last_at"`
}

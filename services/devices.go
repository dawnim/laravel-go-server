package services

import "context"

// DeviceUsers 由宿主解析业务账号，设备标识不参与认证。
type DeviceUsers struct {
	// Bind 只在当前会话首次绑定时返回用户 ID。
	Bind    func(ctx context.Context, deviceID int64, platform string) (int64, error)
	Resolve func(ctx context.Context, number string) (int64, error)
	Lookup  func(ctx context.Context, deviceID int64, ids []int64) (map[int64]DeviceAccount, error)
}

type DeviceAccount struct {
	UniqueID string `json:"unique_id"`
	Name     string `json:"name"`
	Active   bool   `json:"active"`
}

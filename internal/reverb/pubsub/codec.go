package pubsub

import "github.com/dawnim/laravel-go-server/internal/reverb/pusher"

// Keep the upstream JSON format. Secrets and login credentials never cross Redis.
type envelope struct {
	Type    string              `json:"type"`
	AppID   string              `json:"app_id"`
	Payload pusher.EventPayload `json:"payload,omitempty"`
	UserID  string              `json:"user_id,omitempty"`
}

package events

import (
	"fmt"

	"go.laravel.com/broadcast"
)

// InboxChanged contains only a change hint. Content stays behind HTTP authorization.
type InboxChanged struct {
	Name   string  `json:"-"`
	Users  []int64 `json:"-"`
	ID     int64   `json:"id"`
	ReadAt int64   `json:"read_at,omitzero"`
}

func (e InboxChanged) BroadcastAs() string { return e.Name }

func (e InboxChanged) BroadcastOn() []broadcast.Channel {
	channels := make([]broadcast.Channel, 0, len(e.Users))
	for _, id := range e.Users {
		channels = append(channels, broadcast.Presence(fmt.Sprintf("admin.%d", id)))
	}
	return channels
}

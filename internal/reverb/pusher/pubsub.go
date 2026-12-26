package pusher

import (
	"context"

	"github.com/dawnim/laravel-go-server/internal/reverb/apps"
)

// NodePublisher replaces local delivery when Redis fan-out is enabled.
type NodePublisher interface {
	Publish(ctx context.Context, app *apps.Application, ev EventPayload) error
	PublishTerminate(ctx context.Context, app *apps.Application, memberID string) error
}

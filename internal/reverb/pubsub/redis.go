// Package pubsub fans out events to every gateway including the publishing one.
package pubsub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/dawnim/laravel-go-server/internal/reverb/apps"
	"github.com/dawnim/laravel-go-server/internal/reverb/pusher"
)

type Driver struct {
	Client     *redis.Client
	Channel    string
	Apps       apps.Store
	Dispatcher *pusher.Dispatcher
	Log        *slog.Logger
}

// Run reports ready only after SUBSCRIBE is acknowledged. Redis Pub/Sub has
// no replay. Each new subscription must notify existing sockets to catch up.
func (d *Driver) Run(ctx context.Context, ready func(bool)) {
	for ctx.Err() == nil {
		err := d.listen(ctx, ready)
		ready(false)
		if ctx.Err() != nil {
			return
		}
		d.Log.Warn("reverb subscription interrupted", "error", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func (d *Driver) listen(ctx context.Context, ready func(bool)) error {
	sub := d.Client.Subscribe(ctx, d.Channel)
	stop := context.AfterFunc(ctx, func() { _ = sub.Close() })
	defer func() {
		if stop() {
			_ = sub.Close()
		}
	}()
	ack, err := sub.ReceiveTimeout(ctx, 5*time.Second)
	if err != nil {
		return err
	}
	notice, ok := ack.(*redis.Subscription)
	if !ok || notice.Kind != "subscribe" || notice.Channel != d.Channel {
		return errors.New("reverb: expected subscription acknowledgement")
	}
	ready(true)
	// A quiet channel is normal. Only reconnect after a failed heartbeat.
	for ctx.Err() == nil {
		msg, err := sub.ReceiveTimeout(ctx, 5*time.Second)
		var timeout net.Error
		if errors.As(err, &timeout) && timeout.Timeout() {
			if err := sub.Ping(ctx); err != nil {
				return err
			}
			msg, err = sub.ReceiveTimeout(ctx, 3*time.Second)
		}
		if err != nil {
			return err
		}
		switch v := msg.(type) {
		case *redis.Message:
			if err := d.handle([]byte(v.Payload)); err != nil {
				d.Log.Warn("reverb invalid event", "error", err)
			}
		case *redis.Subscription:
			// go-redis can transparently resubscribe after a network error.
			if v.Kind != "subscribe" {
				return fmt.Errorf("reverb: unexpected %s", v.Kind)
			}
			ready(false)
			ready(true)
		}
	}
	return ctx.Err()
}

func (d *Driver) handle(raw []byte) error {
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return err
	}
	app, err := d.Apps.FindByID(env.AppID)
	if err != nil {
		return err
	}
	switch env.Type {
	case "message":
		d.Dispatcher.DispatchLocal(app, env.Payload)
	case "terminate":
		d.Dispatcher.Channels.Terminate(app.ID, env.UserID)
	default:
		return errors.New("reverb: unknown message type")
	}
	return nil
}

func (d *Driver) Publish(ctx context.Context, app *apps.Application, ev pusher.EventPayload) error {
	return d.publish(ctx, envelope{Type: "message", AppID: app.ID, Payload: ev})
}

func (d *Driver) PublishTerminate(ctx context.Context, app *apps.Application, memberID string) error {
	return d.publish(ctx, envelope{Type: "terminate", AppID: app.ID, UserID: memberID})
}

func (d *Driver) publish(ctx context.Context, env envelope) error {
	b, err := json.Marshal(env)
	if err != nil {
		return err
	}
	n, err := d.Client.Publish(ctx, d.Channel, b).Result()
	if err != nil {
		return err
	}
	if n == 0 {
		return errors.New("reverb: no active subscribers")
	}
	return nil
}

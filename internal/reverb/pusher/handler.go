package pusher

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

// Handler dispatches a single decoded WebSocket message from a client.
type Handler struct {
	Channels        *ChannelManager
	ValidateSession ValidateSession
}

func NewHandler(channels *ChannelManager) *Handler {
	return &Handler{Channels: channels}
}

// Acknowledge emits the connection_established message clients expect right
// after the WebSocket upgrade.
func (h *Handler) Acknowledge(c Connection) {
	c.Send(formatPayload("connection_established", map[string]any{
		"socket_id":        c.ID(),
		"activity_timeout": c.App().ActivityTimeout,
	}, ""))
}

// invalidMessage is what Reverb answers for anything it can't act on: a
// malformed frame, an unparsable subscribe payload, or an unknown pusher
// event. The 42xx range tells a Pusher client to reconnect immediately,
// where the 40xx we used to send told it to give up for good.
const invalidMessage = "Invalid message format"

// Handle processes one decoded incoming message.
func (h *Handler) Handle(c Connection, raw []byte) {
	h.HandleContext(context.Background(), c, raw)
}

func (h *Handler) HandleContext(ctx context.Context, c Connection, raw []byte) {
	var msg IncomingMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		c.Send(errorPayload(4200, invalidMessage))
		return
	}

	if strings.HasPrefix(msg.Event, "pusher:") {
		h.handlePusherEvent(ctx, c, msg)
		return
	}
	if strings.HasPrefix(msg.Event, "client-") {
		c.Send(errorPayload(4301, "Client events are disabled"))
		return
	}
	// Unknown event; Reverb is permissive and ignores these.
}

func (h *Handler) handlePusherEvent(ctx context.Context, c Connection, msg IncomingMessage) {
	event := strings.TrimPrefix(msg.Event, "pusher:")
	switch event {
	case "ping":
		c.Send(formatPayload("pong", nil, ""))
	case "pong":
		c.Touch()
	case "subscribe":
		payload, err := decodeSubscribe(msg.Data)
		if err != nil {
			c.Send(errorPayload(4200, invalidMessage))
			return
		}
		h.subscribe(ctx, c, payload)
	case "unsubscribe":
		payload, err := decodeSubscribe(msg.Data)
		if err != nil || payload.Channel == "" {
			return
		}
		h.Channels.Leave(c, payload.Channel)
	default:
		c.Send(errorPayload(4200, invalidMessage))
	}
}

func (h *Handler) subscribe(ctx context.Context, c Connection, p SubscribePayload) {
	kind := classify(p.Channel)
	sub, err := authenticate(c, p, kind)
	if err != nil {
		c.Send(errorPayload(err.code, err.msg))
		return
	}
	if h.ValidateSession != nil && kind == kindPrivate {
		success := h.Channels.joinPrivate(ctx, p.Channel, sub, h.ValidateSession)
		if success == "" {
			c.Send(errorPayload(4009, "Connection is unauthorized"))
			return
		}
		c.Send(success)
		return
	}
	if h.ValidateSession != nil && (kind != kindPresence || sub.userID == "" ||
		!h.ValidateSession(ctx, strings.TrimPrefix(p.Channel, "presence-"), sub.userID) || ctx.Err() != nil) {
		c.Send(errorPayload(4009, "Connection is unauthorized"))
		return
	}
	ch, success, cached, broadcast, err := h.Channels.join(p.Channel, sub)
	if err != nil {
		c.Send(errorPayload(err.code, err.msg))
		return
	}
	c.Send(success)
	if cached != "" {
		c.Send(cached)
	}
	if broadcast != "" {
		ch.BroadcastInternal(broadcast, c.ID())
	}
}

func decodeSubscribe(raw json.RawMessage) (SubscribePayload, error) {
	// Clients may send `data` as either an object or a JSON-encoded string.
	if len(raw) == 0 {
		return SubscribePayload{}, errors.New("empty data")
	}
	var p SubscribePayload
	if raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return p, err
		}
		raw = []byte(s)
	}
	err := json.Unmarshal(raw, &p)
	return p, err
}

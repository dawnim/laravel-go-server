package server

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/coder/websocket"

	"github.com/dawnim/laravel-go-server/internal/reverb/apps"
	"github.com/dawnim/laravel-go-server/internal/reverb/pusher"
)

type outboxEnv struct {
	t        *testing.T
	app      *apps.Application
	server   *httptest.Server
	channels *pusher.ChannelManager
	registry *pusher.Registry
}

func newOutboxEnv(t *testing.T, app *apps.Application) *outboxEnv {
	return newOutboxEnvWith(t, app, nil)
}

// newOutboxEnvWith lets a test wrap the listener — used to shrink socket buffers
// so a peer that stops reading backs the server up predictably instead of
// depending on however much the kernel happens to buffer.
func newOutboxEnvWith(t *testing.T, app *apps.Application, wrap func(net.Listener) net.Listener) *outboxEnv {
	t.Helper()
	am := apps.NewManager([]*apps.Application{app})
	channels := pusher.NewChannelManager()
	registry := pusher.NewRegistry()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	ws := &WSServer{
		Apps: am, Handler: pusher.NewHandler(channels),
		Channels: channels, Registry: registry, Log: log,
	}
	mux := http.NewServeMux()
	mux.Handle("/app/", ws.HTTPHandler())
	srv := httptest.NewUnstartedServer(mux)
	if wrap != nil {
		srv.Listener = wrap(srv.Listener)
	}
	srv.Start()
	t.Cleanup(srv.Close)

	return &outboxEnv{t: t, app: app, server: srv, channels: channels, registry: registry}
}

func outboxTestApp() *apps.Application {
	return &apps.Application{
		ID: "local", Key: "app-key", Secret: "app-secret",
		PingInterval: 60, ActivityTimeout: 30,
		AllowedOrigins: []string{"*"}, MaxMessageSize: 10000,
	}
}

func (e *outboxEnv) dialSocket(ctx context.Context, origin string) (*websocket.Conn, error) {
	u, _ := url.Parse(e.server.URL)
	u.Scheme = "ws"
	u.Path = "/app/" + e.app.Key
	opts := &websocket.DialOptions{}
	if origin != "" {
		opts.HTTPHeader = http.Header{"Origin": []string{origin}}
	}
	c, _, err := websocket.Dial(ctx, u.String(), opts)
	return c, err
}

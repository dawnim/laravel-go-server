package reverb

import (
	"context"
	"crypto/md5"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/coder/websocket"
	"github.com/redis/go-redis/v9"
	"go.laravel.com/broadcast"

	"github.com/dawnim/laravel-go-server/internal/reverb/pusher"
)

type scopeKey struct{}
type logins struct {
	revoked sync.Map
	private func(context.Context, string, string, string) bool
}

func (s *logins) valid(ctx context.Context, name, id string) bool {
	// The Laravel application scope must survive both HTTP upgrades and Redis reconnects.
	if ctx.Value(scopeKey{}) != "host" {
		return false
	}
	_, revoked := s.revoked.Load(id)
	return !revoked && strings.HasPrefix(id, strings.ReplaceAll(name, ".", "-")+"-")
}

type gatewayNode struct {
	*Gateway
	url         string
	broadcaster *broadcast.Broadcaster
}

func startNode(t *testing.T, logins *logins, redisAddr string, interval time.Duration) *gatewayNode {
	t.Helper()
	cfg := Config{AppID: "test", AppKey: "key", AppSecret: "secret", Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), ValidateSession: logins.valid}
	cfg.PrivateChannel = logins.private
	if redisAddr != "" {
		cfg.Redis = redis.NewClient(&redis.Options{Addr: redisAddr, MaxRetries: -1, DialTimeout: 200 * time.Millisecond})
		cfg.Channel = fmt.Sprintf("reverb:%d:%s", os.Getpid(), t.Name())
		t.Cleanup(func() { _ = cfg.Redis.Close() })
	}
	g, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if interval > 0 {
		g.recheckInterval = interval
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	url := "http://" + ln.Addr().String()
	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), scopeKey{}, "host"))
	done := make(chan error, 1)
	go func() { done <- g.serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(14 * time.Second):
			t.Error("gateway failed to stop")
		}
	})
	conn := &broadcast.Reverb{URL: url, AppID: cfg.AppID, Key: cfg.AppKey, Secret: cfg.AppSecret}
	broadcaster := broadcast.New(broadcast.Options{Default: "reverb", Connections: map[string]broadcast.Connection{"reverb": conn}})
	n := &gatewayNode{g, url, broadcaster}
	n.waitReady(t, true)
	return n
}

func (n *gatewayNode) waitReady(t *testing.T, want bool) {
	t.Helper()
	until(t, func() bool {
		res, err := http.Get(n.url + "/up")
		if err != nil {
			return false
		}
		defer res.Body.Close()
		_, _ = io.Copy(io.Discard, res.Body)
		return n.Stats().Ready == want && (want && res.StatusCode == 200 || !want && res.StatusCode == 503)
	})
}
func until(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(7 * time.Second); time.Now().Before(deadline); time.Sleep(15 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("state did not converge")
}

type device struct {
	t      *testing.T
	ws     *websocket.Conn
	socket string
	node   *gatewayNode
}

func (n *gatewayNode) dial(t *testing.T) *device {
	t.Helper()
	ws, _, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(n.url, "http")+"/app/key?protocol=7", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.CloseNow() })
	d := &device{t: t, ws: ws, node: n}
	var hello struct {
		Socket string `json:"socket_id"`
	}
	if err := json.Unmarshal([]byte(d.read("pusher:connection_established")), &hello); err != nil {
		t.Fatal(err)
	}
	d.socket = hello.Socket
	return d
}

func (d *device) send(event string, data any) {
	d.t.Helper()
	raw, err := json.Marshal(map[string]any{"event": event, "data": data})
	if err != nil {
		d.t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(d.t.Context(), 2*time.Second)
	defer cancel()
	if err := d.ws.Write(ctx, websocket.MessageText, raw); err != nil {
		d.t.Fatal(err)
	}
}

// Do not skip unexpected frames. A second local copy must fail the test.
func (d *device) read(event string) string {
	d.t.Helper()
	ctx, cancel := context.WithTimeout(d.t.Context(), 4*time.Second)
	defer cancel()
	_, raw, err := d.ws.Read(ctx)
	if err != nil {
		d.t.Fatalf("waiting for %s: %v", event, err)
	}
	var frame struct{ Event, Data string }
	if err := json.Unmarshal(raw, &frame); err != nil || frame.Event != event {
		d.t.Fatalf("expected %s, received %s", event, raw)
	}
	return frame.Data
}

func (d *device) grant(channel, id string) pusher.SubscribePayload {
	d.t.Helper()
	ch := broadcast.Presence(channel)
	grant, err := d.node.broadcaster.Authorize(d.socket, ch, &broadcast.Member{ID: id})
	if err != nil {
		d.t.Fatal(err)
	}
	return pusher.SubscribePayload{Channel: ch.String(), Auth: grant.Auth, ChannelData: grant.ChannelData}
}

func (d *device) join(channel, id string) {
	d.t.Helper()
	d.send("pusher:subscribe", d.grant(channel, id))
	d.read("pusher_internal:subscription_succeeded")
}

func (d *device) disconnected() {
	d.t.Helper()
	ctx, cancel := context.WithTimeout(d.t.Context(), 3*time.Second)
	defer cancel()
	_, raw, err := d.ws.Read(ctx)
	if err == nil || ctx.Err() != nil {
		d.t.Fatalf("expected server disconnect, got %q (%v)", raw, err)
	}
}

func (n *gatewayNode) publish(t *testing.T, channel, event string) error {
	return n.broadcaster.SendNow(t.Context(), broadcast.Presence(channel), event, map[string]int{"id": 7})
}
func (n *gatewayNode) batch(t *testing.T) int {
	t.Helper()
	const body = `{"batch":[{"channel":"presence-admin.42","name":"one","data":"{}"},{"channel":"presence-admin.42","name":"two","data":"{}"}]}`
	path := "/apps/test/batch_events"
	q := fmt.Sprintf("auth_key=key&auth_timestamp=%d&auth_version=1.0&body_md5=%x", time.Now().Unix(), md5.Sum([]byte(body)))
	sig := pusher.HTTPSignature("secret", "POST", path, q)
	res, err := http.Post(n.url+path+"?"+q+"&auth_signature="+sig, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, res.Body)
	return res.StatusCode
}

func TestGatewaySingleNode(t *testing.T) {
	sessions := &logins{}
	n := startNode(t, sessions, "", 0)
	alice, bob := n.dial(t), n.dial(t)
	alice.join("admin.42", "admin-42-1")
	bob.join("user.42", "user-42-1")
	channels, err := Channels(t.Context(), n.url, "test", "key", "secret", "presence-user.")
	if err != nil || !slices.Equal(channels, []string{"presence-user.42"}) {
		t.Fatalf("personal channels: %v, %v", channels, err)
	}
	if _, err := Channels(t.Context(), n.url, "test", "key", "wrong", "presence-user."); err == nil {
		t.Fatal("listed channels with invalid credentials")
	}
	if err := n.publish(t, "admin.42", "admin.updated"); err != nil {
		t.Fatal(err)
	}
	if err := n.publish(t, "user.42", "user.updated"); err != nil {
		t.Fatal(err)
	}
	if alice.read("admin.updated") != `{"id":7}` || bob.read("user.updated") != `{"id":7}` {
		t.Fatal("unexpected message data")
	}
	alice.send("client-forged", map[string]any{})
	alice.read("pusher:error")
	if status := n.batch(t); status != 200 {
		t.Fatal(status)
	}
	alice.read("one")
	alice.read("two")
	if err := Terminate(t.Context(), n.url, "test", "key", "secret", "admin-42-1"); err != nil {
		t.Fatal(err)
	}
	alice.disconnected()
	bob.send("pusher:ping", nil)
	bob.read("pusher:pong")
	req := httptest.NewRequest("POST", "/apps/test/events", nil)
	req.RemoteAddr = "203.0.113.11:1024"
	w := httptest.NewRecorder()
	n.ServeHTTP(w, req)
	if w.Code != 404 {
		t.Fatal("public API access", w.Code)
	}
}

func TestGatewayPresenceSync(t *testing.T) {
	server := miniredis.RunT(t)
	n := startNode(t, &logins{}, server.Addr(), 0)
	a, b := n.dial(t), n.dial(t)
	sync := func(reset bool, want ...string) {
		t.Helper()
		if err := n.SyncPresence(t.Context(), "online", 20*time.Second, reset); err != nil {
			t.Fatal(err)
		}
		got, err := n.driver.Client.SMembers(t.Context(), "online").Result()
		slices.Sort(got)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("online: %v, want %v, %v", got, want, err)
		}
	}
	a.join("user.7", "user-7-1")
	sync(true, "presence-user.7")
	b.join("user.7", "user-7-2")
	a.read("pusher_internal:member_added")
	before := server.CommandCount()
	sync(false, "presence-user.7")
	if server.CommandCount()-before != 2 { // EXPIRE and the test's SMEMBERS.
		t.Fatal("unchanged roster was rewritten")
	}
	a.send("pusher:unsubscribe", map[string]string{"channel": "presence-user.7"})
	until(t, func() bool { return n.Stats().Subscriptions == 1 })
	a.join("user.9", "user-9-1")
	sync(false, "presence-user.7", "presence-user.9")
	b.ws.CloseNow()
	until(t, func() bool { return n.Stats().Subscriptions == 1 })
	sync(false, "presence-user.9")
	server.FastForward(21 * time.Second)
	if server.Exists("online") {
		t.Fatal("stale gateway still online")
	}
	sync(false, "presence-user.9")
}

func TestGatewayRejectsUnsignedAndRevokedSession(t *testing.T) {
	sessions := &logins{}
	n := startNode(t, sessions, "", 0)
	d := n.dial(t)
	grant := d.grant("admin.42", "admin-42-1")
	d.send("pusher:subscribe", grant)
	d.read("pusher_internal:subscription_succeeded")
	d.send("pusher:unsubscribe", map[string]string{"channel": grant.Channel})
	d.send("pusher:ping", nil)
	d.read("pusher:pong")
	sessions.revoked.Store("admin-42-1", true)
	forged := d.grant("admin.42", "admin-42-2")
	forged.ChannelData = strings.Replace(forged.ChannelData, "-2", "-3", 1)
	for _, bad := range []pusher.SubscribePayload{grant, forged, {Channel: "public"}, {Channel: "presence-admin.42"}, d.grant("admin.42", "user-42-2"), n.dial(t).grant("admin.42", "admin-42-2")} {
		d.send("pusher:subscribe", bad)
		d.read("pusher:error")
	}
	if n.Stats().Subscriptions != 0 {
		t.Fatal("invalid grant accepted")
	}
}

func TestGatewayPeriodicExpiry(t *testing.T) {
	sessions := &logins{}
	n := startNode(t, sessions, "", 25*time.Millisecond)
	d := n.dial(t)
	d.join("admin.42", "admin-42-1")
	sessions.revoked.Store("admin-42-1", true)
	d.disconnected()
}

func TestPersonalSocketSharedChannel(t *testing.T) {
	addr := miniredis.RunT(t).Addr()
	sessions := &logins{}
	sessions.private = func(ctx context.Context, channel, personal, member string) bool {
		_, revoked := sessions.revoked.Load(channel)
		return strings.HasPrefix(personal, "user.") && channel == "bbs.lobby" && !revoked
	}
	a, b := startNode(t, sessions, addr, 0), startNode(t, sessions, addr, 0)
	admin, alice, bob := a.dial(t), a.dial(t), b.dial(t)
	lobby := broadcast.Private("bbs.lobby")
	join := func(d *device, channel broadcast.Channel, allow bool) {
		t.Helper()
		g, err := d.node.broadcaster.Authorize(d.socket, channel, nil)
		if err != nil {
			t.Fatal(err)
		}
		d.send("pusher:subscribe", pusher.SubscribePayload{Channel: channel.String(), Auth: g.Auth})
		if !allow {
			d.read("pusher:error")
		} else if data := d.read("pusher_internal:subscription_succeeded"); data != "" {
			t.Fatalf("private roster exposed: %s", data)
		}
	}
	join(alice, lobby, false)
	admin.join("admin.1", "admin-1-1")
	join(admin, lobby, false)
	alice.join("user.1", "user-1-1")
	bob.join("user.2", "user-2-1")
	join(alice, broadcast.Private("other"), false)
	join(alice, lobby, true)
	join(bob, lobby, true)
	for _, event := range []string{"bbs.lobby.changed", "realtime.closed"} {
		if err := a.broadcaster.SendNow(t.Context(), lobby, event, struct{}{}); err != nil {
			t.Fatal(err)
		}
		alice.read(event)
		bob.read(event)
	}
	until(t, func() bool { return a.Stats().Subscriptions == 2 && b.Stats().Subscriptions == 1 })
	join(alice, lobby, true)
	alice.send("pusher:unsubscribe", map[string]string{"channel": lobby.String()})
	until(t, func() bool { return a.Stats().Subscriptions == 2 })
	if err := b.publish(t, "user.1", "personal"); err != nil {
		t.Fatal(err)
	}
	alice.read("personal")
	join(alice, lobby, true)
	alice.send("pusher:unsubscribe", map[string]string{"channel": "presence-user.1"})
	until(t, func() bool { return a.Stats().Subscriptions == 1 })
	join(alice, lobby, false)
	join(bob, lobby, true)
	sessions.revoked.Store("bbs.lobby", true)
	b.channels.Recheck(context.WithValue(t.Context(), scopeKey{}, "host"), b.validate, false)
	bob.read("realtime.closed")
	join(bob, lobby, false)
	bob.send("pusher:ping", nil)
	bob.read("pusher:pong")
}

func TestGatewayCluster(t *testing.T) {
	addr := os.Getenv("REVERB_TEST_REDIS_ADDR")
	if addr == "" {
		addr = miniredis.RunT(t).Addr()
	}
	sessions := &logins{}
	a, b := startNode(t, sessions, addr, 0), startNode(t, sessions, addr, 0)
	left, right := a.dial(t), b.dial(t)
	left.join("admin.42", "admin-42-1")
	right.join("admin.42", "admin-42-2")
	if os.Getenv("REVERB_TEST_REDIS_ADDR") != "" {
		// Exercise a real idle heartbeat before publishing. No spurious reconnect
		// may produce a resync frame on healthy subscriptions.
		time.Sleep(6 * time.Second)
		a.waitReady(t, true)
		b.waitReady(t, true)
	}
	for i, via := range []*gatewayNode{a, b} {
		name := fmt.Sprintf("updated.%d", i)
		if err := via.publish(t, "admin.42", name); err != nil {
			t.Fatal(err)
		}
		left.read(name)
		right.read(name)
	}
	if status := a.batch(t); status != 200 {
		t.Fatal(status)
	}
	for _, d := range []*device{left, right} {
		d.read("one")
		d.read("two")
	}
	// Another tab for the first device is connected to the other node.
	tab := b.dial(t)
	tab.join("admin.42", "admin-42-1")
	right.read("pusher_internal:member_added")
	sessions.revoked.Store("admin-42-1", true)
	if err := Terminate(t.Context(), b.url, "test", "key", "secret", "admin-42-1"); err != nil {
		t.Fatal(err)
	}
	left.disconnected()
	tab.disconnected()
	right.read("pusher_internal:member_removed")
	if err := a.publish(t, "admin.42", "still.active"); err != nil {
		t.Fatal(err)
	}
	right.read("still.active")
}

func TestGatewayRetryAndRecovery(t *testing.T) {
	mr := miniredis.RunT(t)
	sessions := &logins{}
	n := startNode(t, sessions, mr.Addr(), 0)
	d, expired := n.dial(t), n.dial(t)
	d.join("admin.42", "admin-42-1")
	expired.join("user.42", "user-42-2")
	mr.SetError("ERR publish unavailable")
	var rejected *broadcast.RejectedError
	err := n.publish(t, "admin.42", "retry")
	if !errors.As(err, &rejected) || rejected.Status != 503 || rejected.Permanent() {
		t.Fatalf("expected retriable Laravel broadcast error, got %v", err)
	}
	if status := n.batch(t); status != 503 {
		t.Fatal(status)
	}
	if err := Terminate(t.Context(), n.url, "test", "key", "secret", "admin-42-1"); err == nil {
		t.Fatal("termination error ignored")
	}
	if n.Stats().PublishFailures != 3 {
		t.Fatal(n.Stats())
	}
	mr.SetError("")
	if err := n.publish(t, "admin.42", "retry"); err != nil {
		t.Fatal(err)
	}
	d.read("retry")
	mr.Close()
	n.waitReady(t, false)
	if conn, res, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(n.url, "http")+"/app/key", nil); err == nil || res == nil || res.StatusCode != 503 {
		if conn != nil {
			_ = conn.CloseNow()
		}
		t.Fatalf("unready gateway accepted connection, %v", err)
	}
	sessions.revoked.Store("user-42-2", true)
	if err := mr.Restart(); err != nil {
		t.Fatal(err)
	}
	n.waitReady(t, true)
	d.read("realtime.resync")
	expired.disconnected()
	if err := n.publish(t, "admin.42", "after.recovery"); err != nil {
		t.Fatal(err)
	}
	d.read("after.recovery")
}

// A speculative browser connection may still be sending its first header
// when a deploy stops the gateway. It must not cause a shutdown failure.
func TestGatewayShutdownDuringHandshake(t *testing.T) {
	var conn net.Conn
	t.Cleanup(func() {
		if conn != nil {
			_ = conn.Close()
		}
	})
	node := startNode(t, &logins{}, "", 0)
	var err error
	conn, err = net.Dial("tcp", strings.TrimPrefix(node.url, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.WriteString(conn, "GET /app/key HTTP/1.1\r\nHost: "); err != nil {
		t.Fatal(err)
	}
	node.waitReady(t, true)
}

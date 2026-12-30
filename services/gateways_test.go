package services

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	laravel "go.laravel.com"
	"go.laravel.com/date"
	"go.laravel.com/laraveltest"
	"go.laravel.com/redis"
)

func TestOnlineUsersAcrossGateways(t *testing.T) {
	server := miniredis.RunT(t)
	app := laraveltest.New(t, laravel.Options{Register: func(r *laravel.Registrar) error {
		r.Services(&WorkerPool{WSScaling: true})
		return nil
	}}, laraveltest.Env(map[string]string{
		"REDIS_URL": "redis://" + server.Addr(), "BROADCAST_CONNECTION": "reverb",
		"REVERB_APP_ID": "test", "REVERB_APP_KEY": "key", "REVERB_APP_SECRET": "secret",
	}))
	ctx := app.Context()
	key, _ := gatewayKey(ctx)
	client := redis.From(ctx)
	add := func(name string, age time.Duration, channels ...string) {
		t.Helper()
		g := Gateway{Node: name, PID: 1, UpdatedAt: date.Now(ctx).Add(-age).Unix()}
		g.Ready, g.Scaling = true, true
		if err := publishHeartbeat(ctx, key, g.id(), g); err != nil {
			t.Fatal(err)
		}
		if err := client.SAdd(ctx, g.presenceKey(ctx), channels).Err(); err != nil {
			t.Fatal(err)
		}
	}
	add("a", 0, "presence-user.7", "presence-admin.1")
	add("b", 0, "presence-user.7", "presence-user.3", "presence-user.12")
	add("c", 21*time.Second, "presence-user.5")
	ids, err := OnlineUsers(ctx, "user.")
	if err != nil || !slices.Equal(ids, []string{"3", "7", "12"}) {
		t.Fatalf("online users: %v, %v", ids, err)
	}
	for _, raw := range client.HVals(ctx, key).Val() {
		if strings.Contains(raw, "presence-") {
			t.Fatal("monitor exposes personal channels")
		}
	}
}

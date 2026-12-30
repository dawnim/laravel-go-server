package admin_test

import (
	"context"
	"fmt"
	"net/netip"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/support/geoip"
)

func TestLogLocations(t *testing.T) {
	client := login(t, application(t), "manager")
	ctx := client.Context()
	const ip, city = "223.5.5.5", "中国 浙江省 杭州市 · 电信"
	login := models.AdminLoginLog{UserID: 1, IP: ip}
	if err := model.InsertMany(ctx, []models.AdminLoginLog{login, login, {UserID: 1, IP: "10.0.0.1"}, {UserID: 1, IP: "invalid"}}); err != nil {
		t.Fatal(err)
	}
	op := models.AdminOperationLog{AdminOperationSummary: models.AdminOperationSummary{UserID: 1, IP: "240c::6666"}}
	if err := model.Create(ctx, &op); err != nil {
		t.Fatal(err)
	}
	calls := 0
	laravel.ServicesOf[*geoip.Manager](ctx).Extend(func(_ context.Context, addr netip.Addr, r *geoip.Result) error {
		calls++
		r.Country, r.Organization = "中国", "网络服务商"
		if addr.Is4() {
			r.Province, r.City, r.ISP = "浙江省", "杭州市", "电信"
		} else {
			r.Province, r.City = "北京市", "北京市"
		}
		return nil
	})
	const org = "中国 北京市 · 网络服务商"
	for _, prefix := range []string{"/admin/", "/admin/me/"} {
		calls = 0
		client.GetJSON(prefix+"login-logs?ip="+ip).AssertOK().AssertJSONCount("data.items", 2).
			AssertJSONPath("data.items.0.ip", ip).AssertJSONPath("data.items.0.ip_location", city).AssertJSONPath("data.items.1.ip_location", city)
		if calls != 1 {
			t.Fatalf("lookup count per page: %d", calls)
		}
		client.GetJSON(prefix+"operation-logs").AssertOK().AssertJSONPath("data.items.0.ip_location", org)
		client.GetJSON(fmt.Sprintf("%soperation-logs/%d", prefix, op.ID)).AssertOK().AssertJSONPath("data.ip_location", org)
	}
	client.GetJSON("/admin/login-logs?ip=10.0.0.1").AssertOK().AssertJSONPath("data.items.0.ip_location", "内网")
	client.GetJSON("/admin/login-logs?ip=invalid").AssertOK().AssertJSONPath("data.items.0.ip_location", "")
	client.GetJSON("/admin/dashboard").AssertOK().AssertSee(city)
	alert := models.AdminAlert{Rule: "settings", Evidence: db.NewJSON([]int64{op.ID})}
	if err := model.Create(ctx, &alert); err != nil {
		t.Fatal(err)
	}
	client.GetJSON(fmt.Sprintf("/admin/alerts/%d", alert.ID)).AssertOK().AssertJSONPath("data.records.0.ip_location", org)
}

func TestLocalLogAddresses(t *testing.T) {
	ctx := application(t).Context()
	locations := handlers.LogLocations{}
	for ip, want := range map[string]string{
		"127.0.0.1": "本机", "127.7.8.9": "本机", "::1": "本机", "::ffff:127.0.0.1": "本机",
		"192.168.1.2": "内网", "fd00::123": "内网", "192.0.2.1": "保留地址",
	} {
		if got := locations.Lookup(ctx, ip); got != want {
			t.Errorf("%s: got %q, want %q", ip, got, want)
		}
	}
}

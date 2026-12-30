package alerts_test

import (
	"context"
	"net/netip"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	admin "github.com/dawnim/laravel-go-server"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
	"github.com/dawnim/laravel-go-server/support/geoip"
)

func auditApp(t *testing.T) *laraveltest.Client {
	t.Helper()
	return laraveltest.New(t, laravel.Options{Packages: []laravel.Package{admin.New()}, Drivers: []db.Driver{sqlite.Driver}}, laraveltest.Env(map[string]string{
		"APP_ENV": "testing", "DATABASE_URL": "sqlite::memory:", "CACHE_STORE": "memory",
		"SESSION_DRIVER": "memory", "QUEUE_CONNECTION": "sync", "BROADCAST_CONNECTION": "discard",
	}), laraveltest.RefreshDatabase)
}

func TestAuditPreviewScanAndResolve(t *testing.T) {
	app := auditApp(t)
	ctx := app.Context()
	type data = map[string]any
	var token string
	for _, super := range []bool{false, true} {
		name := "viewer"
		if super {
			name = "owner"
		}
		user := models.AdminUser{Username: name, Name: name, Status: 1, SuperAdmin: super, RoleIDs: db.NewJSON([]int64{}), PositionIDs: db.NewJSON([]int64{})}
		if err := model.Create(ctx, &user); err != nil {
			t.Fatal(err)
		}
		var err error
		token, err = services.StartSession(ctx, user.ID, true)
		if err != nil {
			t.Fatal(err)
		}
		if !super {
			app.WithToken(token).GetJSON("/admin/alerts").AssertStatus(403)
			app.WithToken(token).GetJSON("/admin/alerts/rules").AssertStatus(403)
		}
	}
	client := app.WithToken(token)
	now := date.Now(ctx).Unix()
	ip := "192.0.2.2"
	entry := models.AdminLoginLog{Username: "reader", IP: ip, Status: 2, CreatedAt: now}
	if err := model.InsertMany(ctx, []models.AdminLoginLog{entry, entry, entry}); err != nil {
		t.Fatal(err)
	}
	rules := []data{{"key": "login_ip", "enabled": true, "threshold": 3}, {"key": "settings", "enabled": false, "threshold": 1}}
	const path = "/admin/alerts"
	const hook = "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=never-leak-this-key"
	client.GetJSON(path+"/rules").AssertOK().AssertJSONPath("data.rules.0.threshold", 5)
	client.PutJSON(path+"/rules", data{"wecom": "https://other.invalid"}).AssertStatus(422)
	client.PutJSON(path+"/rules", data{"rules": rules, "wecom": hook}).AssertOK().AssertDontSee(hook)
	client.GetJSON(path + "/rules").AssertOK().AssertDontSee(hook)
	client.GetJSON("/admin/operation-logs/1").AssertOK().AssertDontSee(hook)
	client.PutJSON(path+"/rules", data{"rules": rules, "wecom": ""}).AssertOK()
	client.PostJSON(path+"/preview", data{"from": now - 30, "until": now + 1}).AssertOK().AssertJSONPath("data.total", 1).AssertJSONPath("data.items.0.subject", ip)
	client.PostJSON(path+"/preview", data{"from": now - 31*86400, "until": now}).AssertStatus(422)
	app.AssertDatabaseCount("admin_alerts", 0)
	app.AssertDatabaseCount("admin_notifications", 0)
	for range 2 {
		if err := services.ScanSecurity(ctx); err != nil {
			t.Fatal(err)
		}
	}
	app.AssertDatabaseCount("admin_alerts", 1)
	app.AssertDatabaseCount("admin_notifications", 1)
	client.GetJSON(path+"?status=1&level=high").AssertOK().AssertJSONPath("data.total", 1)
	client.GetJSON(path+"/1").AssertOK().AssertJSONPath("data.alert.hits", 3).AssertJSONPath("data.records.0.ip", ip)
	for _, status := range []int{2, 1, 3} {
		client.PostJSON(path+"/1/actions", data{"status": status, "remark": "checked"}).AssertOK()
	}
	client.PostJSON(path+"/1/actions", data{"status": 3}).AssertStatus(409)
	app.AssertDatabaseCount("admin_alert_actions", 3)
	if err := model.Create(ctx, &entry); err != nil {
		t.Fatal(err)
	}
	if err := services.ScanSecurity(ctx); err != nil {
		t.Fatal(err)
	}
	client.GetJSON(path+"/1").AssertOK().AssertJSONPath("data.alert.status", 3).AssertJSONPath("data.alert.hits", 4).AssertJSONPath("data.actions.0.remark", "checked")
	client.GetJSON(path+"?status=1").AssertOK().AssertJSONPath("data.total", 0)
	app.AssertDatabaseCount("admin_notifications", 1)
}

func TestSecurityRules(t *testing.T) {
	app := auditApp(t)
	ctx := app.Context()
	now := date.Now(ctx).Unix()
	laravel.ServicesOf[*geoip.Manager](ctx).Extend(func(_ context.Context, ip netip.Addr, out *geoip.Result) error {
		out.Country = map[string]string{"1.1.1.1": "A", "8.8.8.8": "B"}[ip.String()]
		return nil
	})
	if err := model.InsertMany(ctx, []models.AdminLoginLog{
		{UserID: 1, Status: 1, IP: "1.1.1.1", Username: "owner", CreatedAt: now - 300},
		{UserID: 1, Status: 1, IP: "8.8.8.8", Username: "owner", CreatedAt: now},
	}); err != nil {
		t.Fatal(err)
	}
	for _, v := range []struct {
		resource, action string
		count            int
		after            any
	}{
		{"users", "update", 1, map[string]any{"role_ids": []int{1}}},
		{"settings", "update_options", 1, map[string]any{}},
		{"departments", "export", 2, map[string]int{"count": 500}},
		{"departments", "destroy", 10, nil},
		{"login-logs", "destroy", 1, nil},
		{"settings", "test-mail", 1, map[string]any{}},
	} {
		for range v.count {
			entry := models.AdminOperationLog{AdminOperationSummary: models.AdminOperationSummary{Resource: v.resource, Action: v.action, Username: "owner", CreatedAt: now, ResourceID: 1}, After: db.NewJSON(v.after)}
			if entry.Resource == "login-logs" {
				entry.ResourceID = 0
			}
			if err := model.Create(ctx, &entry); err != nil {
				t.Fatal(err)
			}
		}
	}
	cfg, err := services.SecuritySettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	items, err := cfg.Evaluate(ctx, now, now+1)
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string]int{"settings": 1, "privilege": 1, "deletion": 10, "export": 1000, "prune": 1, "login_region": 1}
	for _, a := range items {
		if a.Hits != expected[a.Rule] {
			t.Fatalf("%s got %d", a.Rule, a.Hits)
		}
		delete(expected, a.Rule)
	}
	if len(expected) != 0 {
		t.Fatalf("missing %v", expected)
	}
}

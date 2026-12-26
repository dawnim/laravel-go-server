package maillogs_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mail"

	admin "github.com/dawnim/laravel-go-server"
)

type transport struct{ failure error }

func (m *transport) Send(context.Context, *mail.Email) error { return m.failure }

func TestMailLogAndTimeBoundedPruning(t *testing.T) {
	type payload = map[string]any
	sender := &transport{}
	opts := laravel.Options{Packages: []laravel.Package{admin.New()}, Drivers: []db.Driver{sqlite.Driver}, Mailers: map[string]mail.Transport{"test": sender}}
	guest := laraveltest.New(t, opts, laraveltest.Env(map[string]string{
		"APP_ENV": "testing", "DATABASE_URL": "sqlite::memory:", "MAIL_MAILER": "test", "MAIL_FROM_ADDRESS": "sender@example.org",
		"CACHE_STORE": "memory", "SESSION_DRIVER": "memory", "QUEUE_CONNECTION": "sync", "BROADCAST_CONNECTION": "discard",
		"ADMIN_USERNAME": "owner", "ADMIN_PASSWORD": "temporary-password", "BCRYPT_ROUNDS": "4",
	}), laraveltest.RefreshDatabase).Seed("admin:defaults")
	login := func(name string) *laraveltest.Client {
		res := guest.PostJSON("/admin/login", payload{"username": name, "password": "temporary-password"}).AssertOK()
		return guest.WithToken(res.JSON[struct {
			Data struct {
				Token string `json:"token"`
			} `json:"data"`
		}]().Data.Token)
	}
	owner := login("owner")
	const send = "/admin/settings/test-mail"
	const logs = "/admin/mail-logs"
	const token = "test-provider-secret"
	guest.GetJSON(logs).AssertStatus(401)
	owner.PostJSON(send, payload{"email": "test@example.org"}).AssertOK().AssertJSONPath("data", "test")
	sender.failure = errors.New(token)
	owner.PostJSON(send, payload{"email": "error@example.org"}).AssertStatus(502).AssertDontSee(token)
	owner.GetJSON(logs+"?keyword=error&status=2").AssertOK().AssertJSONPath("data.total", 1).
		AssertJSONPath("data.items.0.email", "error@example.org").AssertJSONPath("data.items.0.mailer", "test").
		AssertDontSee(token).AssertDontSee("这是一封系统邮件配置测试")
	owner.GetJSON(logs+"?email=error&subject=not-found").AssertOK().AssertJSONPath("data.total", 0)
	owner.GetJSON(logs+"?email=error&ip=irrelevant").AssertOK().AssertJSONPath("data.total", 1)
	owner.GetJSON(logs+"?sender=sender").AssertOK().AssertJSONPath("data.total", 2)
	owner.GetJSON(logs+"?sender=missing").AssertOK().AssertJSONPath("data.total", 0)
	owner.GetJSON("/admin/operation-logs?route=test-mail").AssertOK().AssertJSONPath("data.total", 2)
	owner.GetJSON(logs+"?status=1").AssertOK().AssertJSONPath("data.total", 1)
	owner.GetJSON("/admin/operation-logs").AssertOK().AssertDontSee(token)

	role := owner.PostJSON("/admin/roles", payload{"name": "日志只读", "code": "logs", "scope": "self", "permissions": []string{"admin.mail-logs.index", "admin.operation-logs.index", "admin.login-logs.index"}}).AssertOK().JSON[struct {
		Data struct {
			ID int64 `json:"id"`
		} `json:"data"`
	}]().Data.ID
	owner.PostJSON("/admin/users", payload{"name": "只读", "username": "reader", "password": "temporary-password", "role_ids": []int64{role}}).AssertOK()
	reader := login("reader")
	reader.GetJSON(logs).AssertOK()
	ctx := guest.Context()
	cutoff := date.Now(ctx).Unix() - 60
	for _, item := range []struct{ resource, table string }{{"mail-logs", "admin_mail_logs"}, {"login-logs", "admin_login_logs"}, {"operation-logs", "admin_operation_logs"}} {
		path := "/admin/" + item.resource
		query := fmt.Sprintf("%s?before=%d", path, cutoff)
		if _, err := db.Table(item.table).WhereEq("id", 1).Update(ctx, db.Values{"created_at": cutoff - 1}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Table(item.table).WhereEq("id", 2).Update(ctx, db.Values{"created_at": cutoff}); err != nil {
			t.Fatal(err)
		}
		owner.GetJSON(fmt.Sprintf("%s?from=%d&until=%d", path, cutoff-1, cutoff)).AssertOK().AssertJSONPath("data.total", 1).AssertJSONPath("data.items.0.id", 1)
		owner.GetJSON(path+"?sort_order=asc&per_page=1").AssertOK().AssertJSONPath("data.items.0.id", 1)
		reader.DeleteJSON(query).AssertStatus(403)
		owner.DeleteJSON(path).AssertStatus(422)
		owner.DeleteJSON(path + "?before=9999999999").AssertStatus(422)
		owner.DeleteJSON(query).AssertOK().AssertJSONPath("data.deleted", 1)
		guest.AssertDatabaseHas(item.table, db.Values{"id": 2, "created_at": cutoff})
		guest.AssertDatabaseHas("admin_operation_logs", db.Values{"action": "destroy", "resource": item.resource})
		reader.DeleteJSON(path + "/2").AssertStatus(403)
		reader.DeleteJSON(path + "?ids=2").AssertStatus(403)
		owner.DeleteJSON(path + "/invalid").AssertStatus(422)
		owner.DeleteJSON(path+"/999").AssertOK().AssertJSONPath("data.deleted", 0)
		owner.DeleteJSON(query + "&ids=2").AssertStatus(422)
		owner.DeleteJSON(path + "?ids=2,abc").AssertStatus(422)
		owner.DeleteJSON(path+"?ids=2,999").AssertOK().AssertJSONPath("data.deleted", 1)
		guest.AssertDatabaseMissing(item.table, db.Values{"id": 2})
		guest.AssertDatabaseHas("admin_operation_logs", db.Values{"action": "destroy", "resource": item.resource})
	}

	for _, id := range []int64{1, 2} {
		if err := db.Table("admin_task_logs").Insert(ctx, db.Values{"id": id, "name": "audit", "created_at": cutoff + id, "task_id": 1, "status": "success", "duration_ms": 12, "code": 200, "error": ""}); err != nil {
			t.Fatal(err)
		}
	}
	const taskLogs = "/admin/tasks/logs"
	reader.DeleteJSON(taskLogs + "?ids=1").AssertStatus(403)
	owner.GetJSON(fmt.Sprintf("%s?from=%d&until=%d", taskLogs, cutoff+1, cutoff+2)).AssertOK().AssertJSONPath("data.total", 1)
	owner.GetJSON(taskLogs+"?sort_order=asc").AssertOK().AssertJSONPath("data.items.0.id", 1)
	owner.DeleteJSON(taskLogs+"?ids=1,2").AssertOK().AssertJSONPath("data.deleted", 2)
	guest.AssertDatabaseHas("admin_operation_logs", db.Values{"action": "destroy", "resource": "task-logs"})
}

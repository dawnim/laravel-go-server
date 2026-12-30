package monitor_test

import (
	"fmt"
	"testing"

	"github.com/alicebob/miniredis/v2"
	laravel "go.laravel.com"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queue"
	"go.laravel.com/redis"

	admin "github.com/dawnim/laravel-go-server"
	"github.com/dawnim/laravel-go-server/services"
)

func TestMonitorNodesAndQueueOperations(t *testing.T) {
	server := miniredis.RunT(t)
	opts := laravel.Options{Packages: []laravel.Package{admin.New(func(a *admin.Admin) { a.Queues.Serial = []string{"wallet"} })}, Drivers: []db.Driver{sqlite.Driver}, Migrations: []db.Migration{{Name: "0001_01_01_000003_create_jobs_table", Run: queue.CreateTables}}}
	guest := laraveltest.New(t, opts, laraveltest.Env(map[string]string{
		"APP_ENV": "testing", "DATABASE_URL": "sqlite::memory:", "BCRYPT_ROUNDS": "4", "ADMIN_USERNAME": "owner", "ADMIN_PASSWORD": "temporary-password",
		"CACHE_STORE": "redis", "CACHE_PREFIX": "ops_", "REDIS_URL": "redis://" + server.Addr(), "REDIS_DB": "0", "REDIS_CACHE_DB": "1", "QUEUE_CONNECTION": "redis", "REDIS_QUEUE": "parallel", "SESSION_DRIVER": "memory", "BROADCAST_CONNECTION": "discard", "ADMIN_NODE_ID": "node-a",
	}), laraveltest.RefreshDatabase).Seed("admin:defaults")
	ctx := guest.Context()
	guest.GetJSON("/admin/service").AssertStatus(401)
	guest.PostJSON("/admin/queues/failures/a/retry", map[string]any{}).AssertStatus(401)
	res := guest.PostJSON("/admin/login", map[string]any{"username": "owner", "password": "temporary-password"}).AssertOK()
	user := guest.WithToken(res.JSON[struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}]().Data.Token)

	pool := laravel.ServicesOf[*services.WorkerPool](ctx)
	if err := pool.ServerHeartbeat().Run(ctx); err != nil {
		t.Fatal(err)
	}
	if err := redis.From(ctx).HSet(ctx, "ops_admin:testing:servers", "node-b", fmt.Sprintf(`{"node":"node-b","pid":42,"updated_at":%d}`, date.Now(ctx).Unix()), "expired", `{"node":"expired","updated_at":1}`).Err(); err != nil {
		t.Fatal(err)
	}
	user.GetJSON("/admin/service").AssertOK().AssertJSONPath("data.node", "node-a").AssertJSONPath("data.nodes.1", "node-b").AssertDontSee("expired")
	user.GetJSON("/admin/service?node=node-b").AssertOK().AssertJSONPath("data.node", "node-b").AssertJSONPath("data.pid", 42)
	user.GetJSON("/admin/service?node=offline").AssertOK().AssertJSONPath("data.offline", true).AssertJSONPath("data.node", "node-a")
	user.GetJSON("/admin/queues").AssertOK().AssertJSONPath("data.items.0.group", "serial").AssertJSONPath("data.items.0.concurrency", 1).AssertJSONPath("data.items.1.name", "telegram").AssertJSONPath("data.items.1.group", "serial").AssertJSONPath("data.items.1.concurrency", 1).AssertJSONPath("data.items.2.group", "parallel")

	user.PostJSON("/admin/tasks", map[string]any{"name": "test", "method": "GET", "url": "https://example.org", "overlap": "queue"}).AssertOK()
	for id, job := range map[string]string{"task": "RunTask", "transfer": "ProcessTransfer"} {
		err := db.Table("failed_jobs").Insert(ctx, db.Values{"job_id": id, "connection": "redis", "queue": "parallel", "error": "secret job error", "failed_at": date.Now(ctx), "payload": fmt.Sprintf(`{"id":"%s","version":1,"job":"github.com/dawnim/laravel-go-server/jobs.%s","data":{"id":1}}`, id, job)})
		if err != nil {
			t.Fatal(err)
		}
	}
	const url = "/admin/queues/failures"
	user.GetJSON(url).AssertOK().AssertJSONPath("data.total", 2).AssertDontSee("secret job error")
	user.PostJSON(url+"/transfer/retry", map[string]any{}).AssertStatus(422)
	user.DeleteJSON(url + "/transfer").AssertOK()
	user.PostJSON(url+"/task/retry", map[string]any{}).AssertOK()
	user.DeleteJSON("/admin/tasks/logs?ids=1").AssertOK().AssertJSONPath("data.deleted", 0)
	guest.AssertDatabaseHas("admin_task_logs", db.Values{"task_id": 1, "status": "waiting"})
	user.PostJSON(url+"/task/retry", map[string]any{}).AssertStatus(404)
	user.GetJSON(url).AssertOK().AssertJSONPath("data.total", 0)
	user.GetJSON("/admin/queues").AssertOK().AssertJSONPath("data.items.2.pending", 1)
}

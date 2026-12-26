package commands

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queue"
	"go.laravel.com/redis"
	"go.laravel.com/routing"

	"github.com/dawnim/laravel-go-server/handlers/queues"
	"github.com/dawnim/laravel-go-server/services"
)

type processPackage struct{}

func (processPackage) Register(r *laravel.Registrar) error {
	RegisterProcesses(r, Queues{Serial: []string{"wallet", "stock"}})

	return nil
}

func processOptions(url string) laravel.Options {
	return laravel.Options{
		Env: config.NewEnv(map[string]string{
			"APP_ENV": "testing", "CACHE_STORE": "redis", "QUEUE_CONNECTION": "redis",
			"REDIS_URL": url, "REDIS_QUEUE": "parallel", "ADMIN_NODE_ID": "test",
		}),
		Packages: []laravel.Package{processPackage{}},
		Jobs:     []any{holdJob{}},
	}
}

func TestPlanSeparatesIndependentQueues(t *testing.T) {
	client := laraveltest.New(t, processOptions("redis://127.0.0.1:1"), laraveltest.Env(map[string]string{
		"BROADCAST_CONNECTION": "reverb", "BROADCAST_QUEUE": "broadcast", "REVERB_APP_ID": "test",
		"REVERB_APP_KEY": "test", "REVERB_APP_SECRET": "test",
	}))
	ctx := client.Context()
	start := Start{pool: laravel.ServicesOf[*services.WorkerPool](ctx)}
	m, err := start.plan(config.From(ctx))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range m.children {
		got = append(got, strings.Join(c.args, " "))
	}
	want := []string{
		"serve",
		"queue:work --queue=wallet --concurrency=1 --sleep=1 redis",
		"queue:work --queue=stock --concurrency=1 --sleep=1 redis",
		"queue:work --queue=parallel --concurrency=2 --sleep=1 redis",
		"queue:work --queue=broadcast --concurrency=2 --sleep=1 redis",
		"schedule:work", "admin:ws",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("started %v", got)
	}

	start.only = "ws"
	ws, err := start.plan(config.From(ctx))
	if err != nil || len(ws.children) != 1 || ws.children[0].Role != "ws" {
		t.Fatalf("WS-only plan %v, %v", ws, err)
	}
	client.Command("admin:start --only=unknown").AssertFailed()
	start.pool.MaxProcesses = 1
	client.Command("admin:start --only=parallel").AssertFailed()
}

func TestScaleRequiresContinuousPressure(t *testing.T) {
	p := pressure{queue: services.WorkerQueue{Concurrency: 4}}
	high := services.QueueDepth{Available: true, Pending: 9, Reserved: 4}
	p.sample(high, 2, 8, true)
	if p.busy != 1 {
		t.Fatal("first sample should only start the expansion window")
	}
	for _, depth := range []services.QueueDepth{
		{Available: true, Delayed: 500}, {Available: true, Pending: 100, Paused: true}, {},
	} {
		p.sample(depth, 2, 8, true)
		if p.busy != 0 {
			t.Fatalf("%+v did not reset pressure", depth)
		}
	}
	p.sample(high, 2, 8, true)
	p.sample(high, 2, 8, true)
	if p.busy != 2 {
		t.Fatal("persistent backlog should permit scaling")
	}
	p.sample(high, 2, 8, false)
	if p.busy != 0 {
		t.Fatal("do not add capacity during startup")
	}

	for range 12 {
		p.sample(services.QueueDepth{Available: true, Reserved: 4}, 2, 8, true)
	}
	if p.idle != 12 {
		t.Fatal("unused extra capacity should be reclaimable")
	}
	p.sample(services.QueueDepth{Available: true, Reserved: 5}, 2, 8, true)
	if p.idle != 0 {
		t.Fatal("existing capacity cannot absorb the workload")
	}
}

func TestPauseSignalStopsScaleUp(t *testing.T) {
	server := miniredis.RunT(t)
	client := laraveltest.New(t, processOptions("redis://"+server.Addr()))
	ctx := client.Context()
	pool := laravel.ServicesOf[*services.WorkerPool](ctx)
	start := Start{pool: pool, only: "parallel"}
	m, err := start.plan(config.From(ctx))
	if err != nil {
		t.Fatal(err)
	}
	m.children[0].Ready = true
	q := pool.Queues[2]
	workers := []services.Worker{{Connection: q.Connection, Queues: []string{q.Name}, Online: true, Concurrency: 2}}
	for range 5 {
		if _, err := queue.Dispatch(ctx, holdJob{ID: "parallel"}); err != nil {
			t.Fatal(err)
		}
	}
	for range 3 {
		m.scale(ctx, workers, true)
	}
	if len(m.children) != 2 {
		t.Fatalf("backlog did not add one worker: %v", m.parallel)
	}
	m.children[1].Ready = true
	workers = append(workers, workers[0])
	client.Command("queue:pause redis:parallel").AssertSuccessful()
	for range 3 {
		m.scale(ctx, workers, true)
	}
	if len(m.children) != 2 {
		t.Fatal("paused queue scaled up")
	}
	client.Command("queue:continue redis:parallel").AssertSuccessful()
	for range 3 {
		m.scale(ctx, workers, true)
	}
	if len(m.children) != 3 {
		t.Fatal("resumed queue never scaled up")
	}
}

type holdJob struct {
	ID string `json:"id"`
}

func (j holdJob) Handle(ctx context.Context) error {
	client := redis.From(ctx)
	if err := client.RPush(ctx, "test:started", j.ID).Err(); err != nil {
		return err
	}
	if j.ID == "slow" {
		if err := client.BLPop(ctx, 45*time.Second, "test:release").Err(); err != nil {
			return err
		}
	}
	if j.ID == "A" {
		return client.BLPop(ctx, 10*time.Second, "test:release").Err()
	}
	return client.RPush(ctx, "test:finished", j.ID).Err()
}

// Run the real queue:work command in the child process spawned by admin:start.
func TestMain(m *testing.M) {
	if url := os.Getenv("ADMIN_WORKER_TEST_URL"); url != "" && len(os.Args) > 1 && os.Args[1] == "queue:work" {
		laravel.Run(processOptions(url))
		return
	}
	os.Exit(m.Run())
}

func TestSerialQueuesRunIndependentlyAndDrain(t *testing.T) {
	url := isolatedRedis(t)
	t.Setenv("ADMIN_WORKER_TEST_URL", url)
	app, err := laravel.New(processOptions(url))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	ctx := app.Context(t.Context())
	pool := laravel.ServicesOf[*services.WorkerPool](ctx)
	client := redis.From(ctx)
	for _, id := range []string{"A", "B"} {
		if _, err := queue.OnQueue("wallet").Dispatch(ctx, holdJob{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := queue.OnQueue("stock").Dispatch(ctx, holdJob{ID: "C"}); err != nil {
		t.Fatal(err)
	}

	run, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		done <- app.Call(run, console.New(nil, io.Discard, os.Stderr), "admin:start", "--only=serial")
	}()
	stop := func() {
		cancel()
		client.RPush(ctx, "test:release", "1")
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
		case <-time.After(15 * time.Second):
			t.Error("worker shutdown timed out")
		}
	}
	defer func() {
		if stop != nil {
			stop()
		}
	}()

	waitUntil(t, func() bool {
		state, ok, err := cache.Get[report](ctx, statusKey(pool))
		return err == nil && ok && state.Ready && client.LLen(ctx, "test:started").Val() >= 2
	})
	if err := app.Call(ctx, console.New(nil, io.Discard, io.Discard), "admin:status", "--json"); err != nil {
		t.Fatal(err)
	}
	if err := app.Call(ctx, console.New(nil, io.Discard, io.Discard), "admin:start", "--only=serial"); err == nil {
		t.Fatal("a second manager started another serial worker")
	}
	events := client.LRange(ctx, "test:finished", 0, -1).Val()
	if !slices.Equal(events, []string{"C"}) {
		t.Fatalf("only the stock job may finish first: %v", events)
	}
	cancel()
	waitUntil(t, func() bool {
		workers, err := services.Workers(ctx)
		return err == nil && len(workers) == 1 && workers[0].Queues[0] == "wallet"
	})
	stop()
	stop = nil
	if got := client.LLen(ctx, "test:started").Val(); got != 2 {
		t.Fatalf("started another job while draining: %d", got)
	}
	depth, err := pool.Queues[0].Depth(ctx)
	if err != nil || depth.Reserved != 0 || depth.Pending != 1 {
		t.Fatalf("wallet B should be waiting after A completed: %+v, %v", depth, err)
	}
	metrics, err := services.QueueMetrics(ctx, 5)
	if err != nil || len(metrics) != 2 || metrics[0].Succeeded != 1 || metrics[1].Succeeded != 1 {
		t.Fatalf("completed jobs were not counted once: %+v %v", metrics, err)
	}
	opts := processOptions(url)
	opts.Routes.Bare = func(r *routing.Router, _ *config.Config) { r.Get("/status", queues.Index) }
	monitor := laraveltest.New(t, opts)
	monitor.GetJSON("/status").AssertOK().
		AssertJSONPath("data.items.0.name", "wallet").
		AssertJSONPath("data.items.0.pending", 1).
		AssertJSONPath("data.items.0.succeeded", 1).
		AssertJSONPath("data.items.1.succeeded", 1)
}

func waitUntil(t *testing.T, ready func() bool) {
	t.Helper()
	timeout := time.After(10 * time.Second)
	for !ready() {
		select {
		case <-timeout:
			t.Fatal("timed out waiting for worker state")
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func isolatedRedis(t *testing.T) string {
	t.Helper()
	if os.Getenv("ADMIN_TEST_REAL_REDIS") != "1" {
		return "redis://" + miniredis.RunT(t).Addr()
	}

	dir, err := os.MkdirTemp("/tmp", "laravel-redis-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "redis.sock")
	cmd := exec.Command("redis-server", "--port", "0", "--unixsocket", socket, "--save", "", "--dir", dir)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Signal(syscall.SIGTERM); _ = cmd.Wait() })
	waitUntil(t, func() bool { _, err := os.Stat(socket); return err == nil })
	return "unix://" + socket
}

// Exercise the real sampling intervals and OS process lifecycle on demand.
func TestParallelQueueScalesAndDrains(t *testing.T) {
	if os.Getenv("ADMIN_TEST_AUTOSCALE") != "1" {
		t.Skip("requires a local redis-server and two minutes")
	}
	t.Setenv("ADMIN_TEST_REAL_REDIS", "1")
	url := isolatedRedis(t)
	t.Setenv("ADMIN_WORKER_TEST_URL", url)
	app, err := laravel.New(processOptions(url))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	ctx := app.Context(t.Context())
	client := redis.From(ctx)
	pool := laravel.ServicesOf[*services.WorkerPool](ctx)
	for range 6 {
		if _, err := queue.Dispatch(ctx, holdJob{ID: "slow"}); err != nil {
			t.Fatal(err)
		}
	}
	run, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		done <- app.Call(run, console.New(nil, io.Discard, os.Stderr), "admin:start", "--only=parallel")
	}()
	release := func() { client.RPush(ctx, "test:release", "1", "2", "3", "4", "5", "6") }
	defer func() {
		cancel()
		release()
		if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	}()
	started := time.Now()
	wait := func(count int, timeout time.Duration) {
		t.Helper()
		deadline := time.After(timeout)
		for {
			state, ok, err := cache.Get[report](ctx, statusKey(pool))
			if err != nil {
				t.Fatal(err)
			}
			if ok && state.Ready && len(state.Processes) == count {
				t.Logf("%s: %d worker(s), %s", time.Since(started).Round(time.Second), count, state.LastScale)
				return
			}
			select {
			case <-deadline:
				t.Fatalf("did not reach %d workers, current state %+v", count, state)
			case <-time.After(200 * time.Millisecond):
			}
		}
	}
	wait(1, 10*time.Second)
	wait(2, 20*time.Second)
	wait(3, 20*time.Second)
	waitUntil(t, func() bool { return client.LLen(ctx, "test:started").Val() == 6 })
	release()
	waitUntil(t, func() bool { return client.LLen(ctx, "test:finished").Val() == 6 })
	wait(2, 75*time.Second)
	wait(1, 75*time.Second)
}

func TestDatabaseQueueIsSerialAndScalingHistoryIsShared(t *testing.T) {
	server := miniredis.RunT(t)
	client := laraveltest.New(t, processOptions("redis://"+server.Addr()))
	ctx := client.Context()
	cfg := config.From(ctx)
	var local = *cfg
	local.Database.Connections = map[string]config.Connection{"reporting": {URL: "sqlite::memory:"}}
	q := Queues{Serial: []string{"wallet"}}.WithDatabaseQueues(&local)
	if !slices.Equal(q.Serial, []string{"wallet", "database-default", "database-reporting"}) {
		t.Fatalf("serial queues: %v", q.Serial)
	}
	if got := q.workers(cfg, 4); len(got) < 3 || got[1].Name != services.DatabaseQueue(cfg, "default") || got[1].Group != "serial" || got[1].Concurrency != 1 {
		t.Fatalf("workers: %+v", got)
	}
	for _, msg := range []string{"grow", "shrink"} {
		if err := services.RecordScaling(ctx, "A", msg); err != nil {
			t.Fatal(err)
		}
	}
	history, err := services.ScalingHistory(ctx)
	if err != nil || len(history) != 2 || history[0].Message != "shrink" || history[1].Node != "A" {
		t.Fatalf("events: %+v, %v", history, err)
	}
}

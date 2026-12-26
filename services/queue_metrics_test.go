package services

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	laravel "go.laravel.com"
	"go.laravel.com/event"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queue"
)

type metricsPackage struct{}

func (metricsPackage) Register(r *laravel.Registrar) error {
	r.Services(&WorkerPool{Node: "sample", Metrics: true})
	r.Jobs(sampleJobs{})
	RegisterQueueMetrics(r)
	return nil
}

// Emit measured durations inside a native worker without sleeping for each job.
type sampleJobs struct {
	Queue string
	Count int
}

func (s sampleJobs) Handle(ctx context.Context) error {
	for i := 0; i <= s.Count; i++ {
		job := queue.JobInfo{ID: queue.JobID(strconv.Itoa(i)), Name: "GenerateReport", Connection: "redis", Queue: s.Queue, Attempt: 2}
		duration := 3 * time.Second
		if i == 0 {
			duration -= time.Millisecond
		}
		if err := event.Dispatch(ctx, queue.JobProcessed{Job: job, Outcome: queue.Succeeded, Duration: duration}); err != nil {
			return err
		}
	}
	return nil
}

func TestSlowJobsSamplesAndBoundsHistory(t *testing.T) {
	server := miniredis.RunT(t)
	app := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{metricsPackage{}}}, laraveltest.Env(map[string]string{
		"APP_ENV": "testing", "REDIS_URL": "redis://" + server.Addr(), "QUEUE_CONNECTION": "redis", "CACHE_STORE": "redis",
	}))
	ctx := app.Context()
	run := func(name string, count int) {
		t.Helper()
		if _, err := queue.Dispatch(ctx, sampleJobs{Queue: name, Count: count}); err != nil {
			t.Fatal(err)
		}
		app.Command("queue:work --stop-when-empty").AssertSuccessful()
	}
	read := func(name string, want int) []SlowJob {
		t.Helper()
		rows, err := SlowJobs(ctx, name)
		if err != nil || len(rows) != want {
			t.Fatalf("queue %q: got %d samples, want %d: %v", name, len(rows), want, err)
		}
		return rows
	}

	run("parallel", 2)
	app.Command("queue:work --stop-when-empty").AssertSuccessful()
	jobs := read("", 2)
	if jobs[0].JobID != "2" || jobs[1].JobID != "1" || jobs[0].DurationMS != 3000 || jobs[0].Attempt != 2 {
		t.Fatalf("unexpected samples: %+v", jobs)
	}
	run("broadcast", sampleLimit-1)
	read("", sampleLimit)
	read("broadcast", sampleLimit-1)
	if got := read("parallel", 1)[0].JobID; got != "2" {
		t.Fatalf("newer sample evicted before older one: %s", got)
	}
	server.FastForward(24*time.Hour + time.Second)
	read("", 0)
}

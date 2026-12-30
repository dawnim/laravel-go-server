package services

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"sync"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/queue"
	"go.laravel.com/redis"
)

type MetricKey struct {
	Minute     int64  `json:"minute"`
	Connection string `json:"connection"`
	Queue      string `json:"queue"`
	Job        string `json:"job"`
}

type QueueMetric struct {
	MetricKey
	Succeeded int   `json:"succeeded"`
	Failed    int   `json:"failed"`
	Retrying  int   `json:"retrying"`
	Released  int   `json:"released"`
	Skipped   int   `json:"skipped"`
	TotalMS   int64 `json:"total_ms"`
	MaxMS     int64 `json:"max_ms"`
}

type counters struct {
	mu      sync.Mutex
	metrics map[MetricKey]QueueMetric
	slow    []SlowJob
}

func RegisterQueueMetrics(r *laravel.Registrar) {
	counts := &counters{metrics: make(map[MetricKey]QueueMetric)}
	r.Listeners(laravel.Listen(counts.record))
	r.Ticks(laravel.Tick{
		Name: "admin.queue-metrics", Every: 10 * time.Second,
		When: laravel.Host.IsWorker, RunOnShutdown: true, Run: counts.flush,
	})
}

func (c *counters) record(ctx context.Context, e queue.JobProcessed) error {
	if host, ok := laravel.CurrentHost(ctx); !ok || !host.IsWorker() {
		return nil
	}
	now := date.Now(ctx)
	key := MetricKey{
		Minute:     now.Truncate(time.Minute).Unix(),
		Connection: e.Job.Connection, Queue: e.Job.Queue, Job: e.Job.Name,
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	total := c.metrics[key]
	total.MetricKey = key
	switch e.Outcome {
	case queue.Succeeded:
		total.Succeeded++
	case queue.Failed:
		total.Failed++
	case queue.Retrying:
		total.Retrying++
	case queue.Released:
		total.Released++
	default:
		total.Skipped++
	}
	total.TotalMS += e.Duration.Milliseconds()
	total.MaxMS = max(total.MaxMS, e.Duration.Milliseconds())
	c.metrics[key] = total
	if e.Duration >= 3*time.Second && len(c.slow) < sampleLimit {
		c.slow = append(c.slow, SlowJob{
			JobID: e.Job.ID, Name: e.Job.Name, Connection: e.Job.Connection, Queue: e.Job.Queue, Attempt: e.Job.Attempt, DurationMS: e.Duration.Milliseconds(), FinishedAt: now.Unix(),
		})
	}

	return nil
}

func metricKey(ctx context.Context, minute int64) string {
	return workerKey(ctx, "metrics:"+strconv.FormatInt(minute, 10))
}

func (c *counters) flush(ctx context.Context) error {
	minute := date.Now(ctx).Truncate(time.Minute).Unix()
	buckets := map[int64][]QueueMetric{}
	c.mu.Lock()
	for key, metric := range c.metrics {
		buckets[key.Minute] = append(buckets[key.Minute], metric)
		if key.Minute < minute {
			delete(c.metrics, key)
		}
	}
	samples := c.slow
	c.slow = nil
	c.mu.Unlock()
	if len(buckets) == 0 {
		return nil
	}

	pool := laravel.ServicesOf[*WorkerPool](ctx)
	worker := Worker{Node: pool.Node, PID: os.Getpid()}
	_, err := redis.From(ctx).Pipelined(ctx, func(pipe redis.Pipeliner) error {
		if len(samples) > 0 {
			key := workerKey(ctx, "slow")
			for _, sample := range samples {
				data, err := json.Marshal(sample)
				if err != nil {
					return err
				}
				pipe.LPush(ctx, key, data)
			}
			pipe.LTrim(ctx, key, 0, sampleLimit-1)
			pipe.Expire(ctx, key, 24*time.Hour)
		}
		for start, metrics := range buckets {
			data, err := json.Marshal(metrics)
			if err != nil {
				return err
			}
			// Replace this worker's minute, so retrying a flush never doubles the count.
			key := metricKey(ctx, start)
			pipe.HSet(ctx, key, worker.ID(), data)
			pipe.Expire(ctx, key, 7*24*time.Hour)
		}

		return nil
	})

	return err
}

func QueueMetrics(ctx context.Context, minutes int) ([]QueueMetric, error) {
	now := date.Now(ctx).Truncate(time.Minute).Unix()
	buckets := make([]*redis.MapStringStringCmd, 0, minutes)
	_, err := redis.From(ctx).Pipelined(ctx, func(pipe redis.Pipeliner) error {
		for i := range minutes {
			buckets = append(buckets, pipe.HGetAll(ctx, metricKey(ctx, now-60*int64(i))))
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	totals := map[MetricKey]QueueMetric{}
	for _, bucket := range buckets {
		for _, data := range bucket.Val() {
			var metrics []QueueMetric
			if err := json.Unmarshal([]byte(data), &metrics); err != nil {
				return nil, fmt.Errorf("decode queue metrics: %w", err)
			}
			for _, m := range metrics {
				total := totals[m.MetricKey]
				total.MetricKey = m.MetricKey
				total.Succeeded += m.Succeeded
				total.Failed += m.Failed
				total.Retrying += m.Retrying
				total.Released += m.Released
				total.Skipped += m.Skipped
				total.TotalMS += m.TotalMS
				total.MaxMS = max(total.MaxMS, m.MaxMS)
				totals[m.MetricKey] = total
			}
		}
	}

	rows := slices.AppendSeq(make([]QueueMetric, 0, len(totals)), maps.Values(totals))
	slices.SortFunc(rows, func(a, b QueueMetric) int {
		return cmp.Or(cmp.Compare(a.Minute, b.Minute), cmp.Compare(a.Connection, b.Connection), cmp.Compare(a.Queue, b.Queue), cmp.Compare(a.Job, b.Job))
	})

	return rows, nil
}

const sampleLimit = 200

type SlowJob struct {
	JobID      queue.JobID `json:"job_id"`
	Name       string      `json:"name"`
	Connection string      `json:"connection"`
	Queue      string      `json:"queue"`
	Attempt    int         `json:"attempt"`
	DurationMS int64       `json:"duration_ms"`
	FinishedAt int64       `json:"finished_at"`
}

func SlowJobs(ctx context.Context, name string) ([]SlowJob, error) {
	if !laravel.ServicesOf[*WorkerPool](ctx).Metrics {
		return []SlowJob{}, nil
	}
	values, err := redis.From(ctx).LRange(ctx, workerKey(ctx, "slow"), 0, sampleLimit-1).Result()
	if err != nil {
		return nil, err
	}
	jobs := make([]SlowJob, 0, len(values))
	for _, raw := range values {
		var job SlowJob
		if err := json.Unmarshal([]byte(raw), &job); err != nil {
			return nil, err
		}
		if name == "" || name == job.Queue {
			jobs = append(jobs, job)
		}
	}
	slices.SortStableFunc(jobs, func(a, b SlowJob) int { return cmp.Compare(b.FinishedAt, a.FinishedAt) })
	return jobs, nil
}

type ScalingEvent struct {
	Node      string `json:"node"`
	Message   string `json:"message"`
	CreatedAt int64  `json:"created_at"`
}

func RecordScaling(ctx context.Context, node, reason string) error {
	event := ScalingEvent{node, reason, date.Now(ctx).Unix()}
	if !SharedMonitor(config.From(ctx)) {
		events, err := ScalingHistory(ctx)
		if err != nil {
			return err
		}
		return cache.Put(ctx, TempScaling, append([]ScalingEvent{event}, events[:min(len(events), 49)]...), 7*24*time.Hour)
	}
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}
	key := workerKey(ctx, "scaling")
	_, err = redis.From(ctx).Pipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.LPush(ctx, key, data)
		pipe.LTrim(ctx, key, 0, 49)
		pipe.Expire(ctx, key, 7*24*time.Hour)
		return nil
	})
	return err
}

func ScalingHistory(ctx context.Context) ([]ScalingEvent, error) {
	if !SharedMonitor(config.From(ctx)) {
		events, _, err := cache.Get[[]ScalingEvent](ctx, TempScaling)
		return events, err
	}
	rows, err := redis.From(ctx).LRange(ctx, workerKey(ctx, "scaling"), 0, 49).Result()
	if err != nil {
		return nil, err
	}
	events := make([]ScalingEvent, len(rows))
	for i, row := range rows {
		if err := json.Unmarshal([]byte(row), &events[i]); err != nil {
			return nil, err
		}
	}
	return events, nil
}

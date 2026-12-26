package commands

import (
	"context"
	"fmt"
	"syscall"

	"github.com/dawnim/laravel-go-server/services"
)

type pressure struct {
	queue services.WorkerQueue
	busy  int
	idle  int
}

func (p *pressure) sample(depth services.QueueDepth, processes, capacity int, ready bool) {
	switch {
	case !ready || !depth.Available || depth.Paused:
		p.busy, p.idle = 0, 0
	case depth.Pending > 0 && depth.Pending+depth.Reserved > int64(capacity):
		p.busy++
		p.idle = 0
	case processes > 1 && depth.Pending == 0 && depth.Reserved <= int64(capacity-p.queue.Concurrency):
		p.idle++
		p.busy = 0
	default:
		p.busy, p.idle = 0, 0
	}
}

func (m *manager) dynamic() bool {
	return len(m.parallel) > 0 && m.pool.MaxProcesses > len(m.parallel)
}

func (m *manager) scale(ctx context.Context, workers []services.Worker, sampled bool) string {
	var grow, shrink *pressure
	total := 0
	for i := range m.parallel {
		p := &m.parallel[i]
		ready, count, capacity := sampled, 0, 0
		for _, item := range m.children {
			if item.Queue == p.queue.Key() {
				count++
				ready = ready && item.Ready && !item.Draining
			}
		}
		total += count
		for _, w := range workers {
			if w.Works(p.queue) && w.Online {
				capacity += w.Concurrency
			}
		}

		depth, err := p.queue.Depth(ctx)
		p.sample(depth, count, capacity, ready && err == nil)
		if p.busy >= 2 && (grow == nil || p.busy > grow.busy) {
			grow = p
		}
		if p.idle >= 12 && (shrink == nil || p.idle > shrink.idle) {
			shrink = p
		}
	}

	if grow != nil && total < m.pool.MaxProcesses {
		grow.busy = 0
		m.children = append(m.children, worker(grow.queue))

		return grow.queue.Key() + " 持续积压，新增一个进程"
	}
	if shrink != nil {
		for i := len(m.children) - 1; i >= 0; i-- {
			item := m.children[i]
			if item.Queue != shrink.queue.Key() {
				continue
			}
			if err := item.running.Signal(syscall.SIGTERM); err != nil {
				m.console.Warn(err.Error())
				return ""
			}
			item.Draining, item.Ready = true, false
			shrink.idle = 0

			return fmt.Sprintf("%s 已空闲 60 秒，排空进程 %d", item.Queue, item.PID)
		}
	}

	return ""
}

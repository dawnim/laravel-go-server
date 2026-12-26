package jobs

import (
	"context"
	"errors"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/queue"
	"go.laravel.com/schedule"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/services"
)

type ProcessTransfer struct {
	ID int64 `json:"id"`
}

func RegisterTransfers(r *laravel.Registrar) {
	services.RegisterTransferResource(r, services.PositionsSheet)
	r.Jobs(ProcessTransfer{})
	r.Schedule(func(_ context.Context, s *schedule.Schedule) {
		s.Call("admin:transfers-expire", services.ExpireTransfers).Hourly().WithoutOverlapping().OnOneRunner()
	})
}

func (ProcessTransfer) JobOptions() queue.Options {
	return queue.Options{Queue: "parallel", Tries: 3, Backoff: []time.Duration{10 * time.Second, time.Minute}}
}

func (j ProcessTransfer) Handle(ctx context.Context) error {
	err := services.RunTransfer(ctx, j.ID)
	var invalid *web.Error
	if errors.As(err, &invalid) && invalid.Status < 500 {
		return queue.Fail(err)
	}
	return err
}

func (j ProcessTransfer) Failed(ctx context.Context, err error) error {
	return services.FailTransfer(ctx, j.ID, err)
}

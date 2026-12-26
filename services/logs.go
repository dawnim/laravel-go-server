package services

import (
	"context"

	"go.laravel.com/db"
)

// DeleteLogBatches 分批提交，手动清理时每批删除和审计在同一事务。
func DeleteLogBatches(ctx context.Context, q *db.Query, audit func(context.Context, int64) error) (int64, error) {
	const batchSize = 500
	var total int64
	for {
		var n int64
		var more bool
		err := db.Transaction(ctx, func(ctx context.Context) error {
			ids, err := q.OrderBy("created_at").OrderBy("id").Limit(batchSize).Pluck[int64](ctx, "id")
			if err != nil || len(ids) == 0 {
				return err
			}
			more = len(ids) == batchSize
			n, err = q.WhereIn("id", ids).Delete(ctx)
			if err != nil || n == 0 || audit == nil {
				return err
			}
			return audit(ctx, n)
		})
		if err != nil {
			return total, err
		}
		total += n
		if !more {
			return total, nil
		}
	}
}

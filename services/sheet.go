package services

import (
	"context"
	"io"
	"slices"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"github.com/dawnim/laravel-go-server/models"
)

// Sheet describes a create-only import and the corresponding filtered export.
// Parse must validate the row and set any fields normally filled by model hooks.
type Sheet[T any] struct {
	Name, Label string
	Columns     []string
	Keys        []string
	Allow       TransferPolicy
	Query       func(context.Context, models.TransferFilters) *model.Builder[T]
	Scope       func(context.Context, *model.Builder[T]) (*model.Builder[T], error)
	Values      func(T) []string
	Parse       func(context.Context, int, []string) (T, error)
	Audit       func(T) any
	Validate    func(context.Context, []T, []int) error
	Transaction func(context.Context, func(context.Context) error) error
}

type TransferPolicy func(context.Context, *models.AdminUser, models.AdminTransfer) bool

func AllowTransfer(resource string) TransferPolicy {
	return func(_ context.Context, u *models.AdminUser, t models.AdminTransfer) bool {
		return u.Can(resource+".index") && u.Can(resource+"."+t.Kind)
	}
}

func (s Sheet[T]) query(ctx context.Context, filters models.TransferFilters) (*model.Builder[T], error) {
	q := s.Query(ctx, filters)
	if s.Scope != nil {
		return s.Scope(ctx, q)
	}
	return q, nil
}

func (s Sheet[T]) Resource() TransferResource {
	return TransferResource{
		Name: s.Name, Label: s.Label, Columns: s.Columns, Keys: s.Keys, Allow: s.Allow,
		Count: func(ctx context.Context, f models.TransferFilters) (int, error) {
			q, err := s.query(ctx, f)
			if err != nil {
				return 0, err
			}
			return q.Count(ctx)
		},
		Each: func(ctx context.Context, f models.TransferFilters, write func([]string) error) error {
			q, err := s.query(ctx, f)
			if err != nil {
				return err
			}
			for item, err := range q.LazyByIDDesc(ctx, 500) {
				if err != nil {
					return err
				}
				if err := write(s.Values(item)); err != nil {
					return err
				}
			}
			return nil
		},
		Import: s.importRows,
	}
}

func (s Sheet[T]) importRows(ctx context.Context, user models.AdminUser, t models.AdminTransfer, src io.Reader, done func(context.Context, int) error) (int, error) {
	var rows []T
	var lines []int
	count, err := ReadSheet(ctx, src, t.Format, s.Columns, 0, func(line int, cols []string) error {
		row, err := s.Parse(ctx, line, cols)
		if err != nil {
			return err
		}
		rows = append(rows, row)
		lines = append(lines, line)
		return nil
	})
	if err != nil {
		return 0, err
	}
	transaction := s.Transaction
	if transaction == nil {
		transaction = db.Transaction
	}
	err = transaction(ctx, func(ctx context.Context) error {
		if s.Validate != nil {
			if err := s.Validate(ctx, rows, lines); err != nil {
				return err
			}
		}
		for batch := range slices.Chunk(rows, 500) {
			if err := model.InsertMany(ctx, batch); err != nil {
				return err
			}
			entry := models.AdminOperationLog{AdminOperationSummary: models.AdminOperationSummary{
				UserID: user.ID, Username: user.Username, Resource: s.Name, ResourceID: t.ID, Action: "import",
				Message: "导入" + s.Label, Status: 1, CreatedAt: date.Now(ctx).Unix(),
			}}
			if s.Audit != nil {
				after := make([]any, len(batch))
				for i, row := range batch {
					after[i] = s.Audit(row)
				}
				entry.After = db.NewJSON[any](after)
			} else {
				entry.After = db.NewJSON[any](map[string]int{"count": len(batch)})
			}
			if err := model.Create(ctx, &entry); err != nil {
				return err
			}
		}
		// A redelivery must never see committed rows with a pending transfer.
		return done(ctx, count)
	})
	return count, err
}

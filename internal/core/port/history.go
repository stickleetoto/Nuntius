package port

import (
	"context"

	"nuntius/internal/core/model"
)

type HistoryStorage interface {
	Record(context.Context, model.WatchBatch) error
	Recent(ctx context.Context, limit int) ([]model.WatchBatch, error)
}

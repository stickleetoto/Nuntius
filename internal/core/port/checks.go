package port

import (
	"context"

	"nuntius/internal/core/model"
)

type TraceStorage interface {
	// SaveTrace refuses a name that another saved trace already uses.
	SaveTrace(context.Context, model.SavedTrace) error
	// Traces returns the newest entries first. A limit of 0 means all.
	Traces(ctx context.Context, limit int) ([]model.SavedTrace, error)
	RemoveTrace(ctx context.Context, id string) error
}

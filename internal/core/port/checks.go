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

// CheckSlots limits how many active measurements run at once on this device,
// across all Nuntius processes.
type CheckSlots interface {
	// AcquireSlot waits for a free slot until ctx ends.
	AcquireSlot(ctx context.Context) (release func(), err error)
}

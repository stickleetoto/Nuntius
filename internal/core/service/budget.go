package service

import (
	"context"
	"time"

	"nuntius/internal/core/port"
)

// MaxCheckTime bounds one measurement even when the caller sets no limit.
const MaxCheckTime = 10 * time.Minute

// Budget limits active measurements. Its zero value only applies MaxCheckTime.
type Budget struct {
	Slots   port.CheckSlots
	MaxTime time.Duration
}

// enter waits for a free slot. The time limit starts once the slot is held.
func (b Budget) enter(ctx context.Context) (context.Context, func(), error) {
	release := func() {}
	if b.Slots != nil {
		var err error
		if release, err = b.Slots.AcquireSlot(ctx); err != nil {
			return nil, nil, err
		}
	}
	limit := MaxCheckTime
	if b.MaxTime > 0 {
		limit = min(limit, b.MaxTime)
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	return ctx, func() { cancel(); release() }, nil
}

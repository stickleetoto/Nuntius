package port

import (
	"context"
	"errors"
	"net/netip"
	"time"

	"nuntius/internal/core/model"
)

type TraceStorage interface {
	// SaveTrace refuses a name that another saved trace already uses.
	SaveTrace(context.Context, model.SavedTrace) error
	// Traces returns the newest entries first. A limit of 0 means all.
	Traces(ctx context.Context, limit int) ([]model.SavedTrace, error)
	RemoveTrace(ctx context.Context, id string) error
}

var (
	// ErrChecksBusy means that every slot stayed taken until the time limit.
	ErrChecksBusy = errors.New("too many checks are already running on this device")
	// ErrNoSlots means that the slots cannot be used at all.
	ErrNoSlots = errors.New("the number of concurrent checks is not limited, because the Nuntius directory is not writable")
)

// CheckSlots limits how many active measurements run at once on this device,
// across all Nuntius processes.
type CheckSlots interface {
	// AcquireSlot waits for a free slot until ctx ends.
	AcquireSlot(ctx context.Context) (release func(), err error)
}

type TargetStorage interface {
	Targets(context.Context) ([]model.TargetProfile, error)
	// UpdateTargets runs edit under an exclusive lock and stores its result only
	// when it returns no error.
	UpdateTargets(ctx context.Context, edit func([]model.TargetProfile) ([]model.TargetProfile, error)) error
}

type ResolverStorage interface {
	Resolvers(context.Context) ([]model.ApprovedResolver, error)
	UpdateResolvers(ctx context.Context, edit func([]model.ApprovedResolver) ([]model.ApprovedResolver, error)) error
}

// DNSClient sends one question to one resolver. DNS failures are part of the
// answer; an error means the query was invalid or cancelled.
type DNSClient interface {
	Query(ctx context.Context, server netip.AddrPort, name string, kind model.DNSRecordType, timeout time.Duration) (model.DNSAnswer, error)
}

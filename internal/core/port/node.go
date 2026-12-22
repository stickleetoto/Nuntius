package port

import (
	"context"
	"errors"
	"strings"

	"nuntius/internal/core/model"
)

var (
	ErrNoIdentity = errors.New("this device has no Nuntius ID yet")
	ErrNotFound   = errors.New("not found")
	// ErrConflict means an ID is already stored with different contents.
	ErrConflict = errors.New("ID is already used by different contents")
)

// DamagedError lists stored entries that could not be decoded. A read that
// returns it directly, not wrapped, also returns every other entry.
type DamagedError struct{ Entries []DamagedEntry }

type DamagedEntry struct{ ID, Path string }

// Error leaves out paths because it can reach MCP clients.
func (e *DamagedError) Error() string {
	return "damaged entries: " + strings.Join(e.IDs(), ", ")
}

func (e *DamagedError) IDs() []string {
	ids := make([]string, len(e.Entries))
	for i, entry := range e.Entries {
		ids[i] = entry.ID
	}
	return ids
}

type NodeStorage interface {
	// Identity returns ErrNoIdentity until EnsureIdentity has succeeded once.
	Identity(context.Context) (model.NodeIdentity, error)
	EnsureIdentity(context.Context) (model.NodeIdentity, error)
	Nodes(context.Context) ([]model.Node, error)
	// UpdateNodes runs edit under an exclusive lock and stores its result only
	// when it returns no error.
	UpdateNodes(ctx context.Context, edit func([]model.Node) ([]model.Node, error)) error
}

type ObservationStorage interface {
	// SaveObservation reports false when the same observation is already stored,
	// and how many old entries retention removed to make room.
	SaveObservation(context.Context, model.Observation) (added bool, removed int, err error)
	// Observations returns the newest entries first. A limit of 0 means all.
	// Damaged entries are skipped and reported with a DamagedError.
	Observations(ctx context.Context, nodeID string, limit int) ([]model.Observation, error)
	ObservationIndex(ctx context.Context, nodeID string) ([]model.ObservationKey, error)
	// DeleteObservations removes one observation, or all of a device when
	// observationID is empty, and returns how many were removed.
	DeleteObservations(ctx context.Context, nodeID, observationID string) (int, error)
}

type ComparisonStorage interface {
	SaveComparison(context.Context, model.NodeComparison) error
	// Comparisons returns the newest entries first and skips damaged ones like
	// ObservationStorage.
	Comparisons(ctx context.Context, limit int) ([]model.NodeComparison, error)
}

// LinkInspector classifies interfaces without elevated privileges or traffic.
type LinkInspector interface {
	Kinds(context.Context, []model.NetworkInterface) map[string]model.LinkKind
	// Egress names the interface the OS would use for each family, or "".
	Egress(context.Context, []model.NetworkInterface) (ipv4, ipv6 string)
}

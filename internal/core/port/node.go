package port

import (
	"context"
	"errors"

	"nuntius/internal/core/model"
)

var (
	ErrNoIdentity = errors.New("this device has no Nuntius ID yet")
	ErrNotFound   = errors.New("not found")
	// ErrConflict means an ID is already stored with different contents.
	ErrConflict = errors.New("ID is already used by different contents")
)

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
	// SaveObservation reports false when the same observation is already stored.
	SaveObservation(context.Context, model.Observation) (added bool, err error)
	// Observations returns the newest entries first. A limit of 0 means all.
	Observations(ctx context.Context, nodeID string, limit int) ([]model.Observation, error)
	ObservationIndex(ctx context.Context, nodeID string) ([]model.ObservationKey, error)
}

type ComparisonStorage interface {
	SaveComparison(context.Context, model.NodeComparison) error
	Comparisons(ctx context.Context, limit int) ([]model.NodeComparison, error)
}

// LinkInspector classifies interfaces without elevated privileges or traffic.
type LinkInspector interface {
	Kinds(context.Context, []model.NetworkInterface) map[string]model.LinkKind
	// Egress names the interface the OS would use for each family, or "".
	Egress(context.Context, []model.NetworkInterface) (ipv4, ipv6 string)
}

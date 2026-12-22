// Package nodestore keeps the device identity, registry, imported observations
// and saved comparisons under the Nuntius directory.
package nodestore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
	"nuntius/internal/core/service"
	"nuntius/internal/storage/atomicfile"
	"nuntius/internal/storage/filelock"
	"nuntius/internal/storage/records"
)

const (
	schemaVersion = 1

	MaxObservationsPerNode = 1000
	MaxComparisons         = 100
)

type Store struct{ dir string }

// New uses the node directory below the Nuntius state root.
func New(root string) *Store { return &Store{dir: filepath.Join(root, "node")} }

type registry struct {
	Version int          `json:"schema_version"`
	Nodes   []model.Node `json:"nodes"`
}

func (s *Store) Identity(ctx context.Context) (model.NodeIdentity, error) {
	var identity model.NodeIdentity
	err := s.read(ctx, "identity.json", &identity)
	if errors.Is(err, os.ErrNotExist) {
		return model.NodeIdentity{}, port.ErrNoIdentity
	}
	if err != nil {
		return model.NodeIdentity{}, err
	}
	if identity.Version != schemaVersion || !service.ValidID(service.NodeIDPrefix, identity.ID) {
		return model.NodeIdentity{}, s.damaged("identity.json")
	}
	return identity, nil
}

func (s *Store) EnsureIdentity(ctx context.Context) (model.NodeIdentity, error) {
	release, err := s.lock(ctx)
	if err != nil {
		return model.NodeIdentity{}, err
	}
	defer release()
	identity, err := s.Identity(ctx)
	if !errors.Is(err, port.ErrNoIdentity) {
		return identity, err
	}
	identity = model.NodeIdentity{Version: schemaVersion, ID: service.NewID(service.NodeIDPrefix), CreatedAt: time.Now().UTC()}
	return identity, s.write("identity.json", identity)
}

func (s *Store) Nodes(ctx context.Context) ([]model.Node, error) {
	var stored registry
	err := s.read(ctx, "registry.json", &stored)
	if errors.Is(err, os.ErrNotExist) {
		return []model.Node{}, nil
	}
	if err != nil {
		return nil, err
	}
	if stored.Version != schemaVersion {
		return nil, s.damaged("registry.json")
	}
	for _, node := range stored.Nodes {
		if !service.ValidID(service.NodeIDPrefix, node.ID) {
			return nil, s.damaged("registry.json")
		}
	}
	return stored.Nodes, nil
}

func (s *Store) UpdateNodes(ctx context.Context, edit func([]model.Node) ([]model.Node, error)) error {
	release, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	nodes, err := s.Nodes(ctx)
	if err != nil {
		return err
	}
	if nodes, err = edit(nodes); err != nil {
		return err
	}
	return s.write("registry.json", registry{Version: schemaVersion, Nodes: nodes})
}

func (s *Store) SaveObservation(ctx context.Context, o model.Observation) (added bool, removed int, err error) {
	if !service.ValidID(service.ObservationIDPrefix, o.ID) {
		return false, 0, errors.New("invalid observation ID")
	}
	dir, err := s.observations(o.NodeID)
	if err != nil {
		return false, 0, err
	}
	release, err := s.lock(ctx)
	if err != nil {
		return false, 0, err
	}
	defer release()
	result, err := dir.Add(ctx, records.Key{At: o.ObservedAt, ID: o.ID}, o)
	return result.Added, len(result.Removed), err
}

func (s *Store) Observations(ctx context.Context, nodeID string, limit int) ([]model.Observation, error) {
	dir, err := s.observations(nodeID)
	if err != nil {
		return nil, err
	}
	return records.Load[model.Observation](ctx, dir, limit)
}

func (s *Store) ObservationIndex(_ context.Context, nodeID string) ([]model.ObservationKey, error) {
	dir, err := s.observations(nodeID)
	if err != nil {
		return nil, err
	}
	keys, err := dir.Keys()
	if err != nil {
		return nil, err
	}
	out := make([]model.ObservationKey, len(keys))
	for i, key := range keys {
		out[i] = model.ObservationKey{ID: key.ID, ObservedAt: key.At}
	}
	return out, nil
}

func (s *Store) DeleteObservations(ctx context.Context, nodeID, observationID string) (int, error) {
	dir, err := s.observations(nodeID)
	if err != nil {
		return 0, err
	}
	release, err := s.lock(ctx)
	if err != nil {
		return 0, err
	}
	defer release()
	return dir.RemoveID(observationID)
}

func (s *Store) SaveComparison(ctx context.Context, c model.NodeComparison) error {
	if !service.ValidID(service.ComparisonIDPrefix, c.ID) {
		return errors.New("invalid comparison ID")
	}
	release, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	_, err = s.comparisons().Add(ctx, records.Key{At: c.CreatedAt, ID: c.ID}, c)
	return err
}

func (s *Store) Comparisons(ctx context.Context, limit int) ([]model.NodeComparison, error) {
	return records.Load[model.NodeComparison](ctx, s.comparisons(), limit)
}

// observations builds a path from a node ID only after checking its shape.
func (s *Store) observations(nodeID string) (records.Dir, error) {
	if !service.ValidID(service.NodeIDPrefix, nodeID) {
		return records.Dir{}, errors.New("invalid node ID")
	}
	return records.Dir{Path: filepath.Join(s.dir, "observations", nodeID), Max: MaxObservationsPerNode}, nil
}

func (s *Store) comparisons() records.Dir {
	return records.Dir{Path: filepath.Join(s.dir, "comparisons"), Max: MaxComparisons}
}

func (s *Store) lock(ctx context.Context) (func(), error) {
	return filelock.Acquire(ctx, filepath.Join(s.dir, "node.lock"))
}

func (s *Store) read(ctx context.Context, name string, into any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := atomicfile.Read(filepath.Join(s.dir, name))
	if err != nil {
		return err
	}
	if json.Unmarshal(data, into) != nil {
		return s.damaged(name)
	}
	return nil
}

// damaged never repairs automatically: replacing an unreadable file would
// silently give the device a new ID or drop registrations.
func (s *Store) damaged(name string) error {
	return fmt.Errorf("%s is damaged or from an unsupported version; restore it from a backup or move it away", filepath.Join(s.dir, name))
}

func (s *Store) write(name string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(s.dir, name), append(data, '\n'), 0o600)
}

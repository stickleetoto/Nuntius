package nodestore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
	"nuntius/internal/core/service"
	"nuntius/internal/storage/filelock"
	"nuntius/internal/storage/records"
)

// MaxTraces is the number of saved traces kept per device.
const MaxTraces = 200

// Checks keeps what belongs to active measurements: saved traces, approved
// targets and approved resolvers.
type Checks struct{ files Store }

// NewChecks uses the checks directory below the Nuntius state root.
func NewChecks(root string) *Checks { return &Checks{files: Store{dir: filepath.Join(root, "checks")}} }

func (c *Checks) traces() records.Dir {
	return records.Dir{Path: filepath.Join(c.files.dir, "traces"), Max: MaxTraces}
}

func (c *Checks) SaveTrace(ctx context.Context, trace model.SavedTrace) error {
	if !service.ValidID(service.TraceIDPrefix, trace.ID) {
		return errors.New("invalid trace ID")
	}
	release, err := c.files.lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	if trace.Name != "" {
		stored, err := c.Traces(ctx, 0)
		if _, damaged := err.(*port.DamagedError); err != nil && !damaged {
			return err
		}
		for _, other := range stored {
			if strings.EqualFold(other.Name, trace.Name) {
				return fmt.Errorf("a saved trace is already named %q", other.Name)
			}
		}
	}
	_, err = c.traces().Add(ctx, records.Key{At: trace.SavedAt, ID: trace.ID}, trace)
	return err
}

// Traces returns the readable traces together with a port.DamagedError when
// some were skipped.
func (c *Checks) Traces(ctx context.Context, limit int) ([]model.SavedTrace, error) {
	traces, err := records.Load[model.SavedTrace](ctx, c.traces(), limit)
	if _, damaged := err.(*port.DamagedError); err != nil && !damaged {
		return nil, err
	}
	for _, trace := range traces {
		if trace.Version != service.SavedTraceVersion {
			return nil, fmt.Errorf("saved trace %s is from an unsupported version", trace.ID)
		}
	}
	return traces, err
}

func (c *Checks) RemoveTrace(ctx context.Context, id string) error {
	release, err := c.files.lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	keys, err := c.traces().Keys()
	if err != nil {
		return err
	}
	for _, key := range keys {
		if key.ID == id {
			return c.traces().Remove(key)
		}
	}
	return fmt.Errorf("saved trace %q: %w", id, port.ErrNotFound)
}

// MaxConcurrentChecks is shared by every Nuntius process of this installation.
const MaxConcurrentChecks = 4

func (c *Checks) AcquireSlot(ctx context.Context) (func(), error) {
	var paths []string
	for i := range MaxConcurrentChecks {
		paths = append(paths, filepath.Join(c.files.dir, fmt.Sprintf("slot-%d.lock", i+1)))
	}
	release, err := filelock.AcquireAny(ctx, paths...)
	switch {
	case err == nil:
		return release, nil
	case ctx.Err() != nil:
		return nil, fmt.Errorf("%d checks are already running on this device: %w", MaxConcurrentChecks, ctx.Err())
	default:
		return nil, fmt.Errorf("cannot reserve a check slot, set NUNTIUS_HOME to a writable directory: %w", err)
	}
}

func (c *Checks) Targets(ctx context.Context) ([]model.TargetProfile, error) {
	return readList[model.TargetProfile](ctx, c, "targets.json")
}

func (c *Checks) UpdateTargets(ctx context.Context, edit func([]model.TargetProfile) ([]model.TargetProfile, error)) error {
	return updateList(ctx, c, "targets.json", edit)
}

func (c *Checks) Resolvers(ctx context.Context) ([]model.ApprovedResolver, error) {
	return readList[model.ApprovedResolver](ctx, c, "resolvers.json")
}

func (c *Checks) UpdateResolvers(ctx context.Context, edit func([]model.ApprovedResolver) ([]model.ApprovedResolver, error)) error {
	return updateList(ctx, c, "resolvers.json", edit)
}

type list[T any] struct {
	Version int `json:"schema_version"`
	Items   []T `json:"items"`
}

func readList[T any](ctx context.Context, c *Checks, name string) ([]T, error) {
	var stored list[T]
	err := c.files.read(ctx, name, &stored)
	if errors.Is(err, os.ErrNotExist) {
		return []T{}, nil
	}
	if err == nil && stored.Version != schemaVersion {
		err = c.files.damaged(name)
	}
	return stored.Items, err
}

func updateList[T any](ctx context.Context, c *Checks, name string, edit func([]T) ([]T, error)) error {
	release, err := c.files.lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	items, err := readList[T](ctx, c, name)
	if err != nil {
		return err
	}
	if items, err = edit(items); err != nil {
		return err
	}
	return c.files.write(name, list[T]{Version: schemaVersion, Items: items})
}

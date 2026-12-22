// Package records stores immutable JSON entries as one file each. The UTC time
// and ID in every name allow ordering and duplicate checks without opening files.
package records

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"nuntius/internal/core/port"
	"nuntius/internal/storage/atomicfile"
)

const timeLayout = "20060102T150405.000000000Z"

var namePattern = regexp.MustCompile(`^([0-9]{8}T[0-9]{6}\.[0-9]{9}Z)-([a-z]+-[0-9a-f]{32})\.json$`)

// Dir keeps the newest Max entries of one directory. Writers must serialize
// their calls; readers need no lock.
type Dir struct {
	Path string
	Max  int
}

type Key struct {
	At time.Time
	ID string
}

func (k Key) name() string { return k.At.UTC().Format(timeLayout) + "-" + k.ID + ".json" }

// Keys returns entries newest first. Unrelated files are ignored.
func (d Dir) Keys() ([]Key, error) {
	entries, err := os.ReadDir(d.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]Key, 0, len(entries))
	for _, e := range entries {
		m := namePattern.FindStringSubmatch(e.Name())
		if m == nil || !e.Type().IsRegular() {
			continue
		}
		at, err := time.Parse(timeLayout, m[1])
		if err != nil {
			continue
		}
		out = append(out, Key{At: at, ID: m[2]})
	}
	slices.Reverse(out)
	return out, nil
}

// Result describes what Add did.
type Result struct {
	Added   bool
	Removed []Key
}

// Add stores value once. Equal contents under the same ID are a duplicate;
// different contents return port.ErrConflict.
func (d Dir) Add(ctx context.Context, key Key, value any) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	data, err := json.Marshal(value)
	if err != nil {
		return Result{}, err
	}
	data = append(data, '\n')
	keys, err := d.Keys()
	if err != nil {
		return Result{}, err
	}
	for _, existing := range keys {
		if existing.ID != key.ID {
			continue
		}
		stored, err := atomicfile.Read(filepath.Join(d.Path, existing.name()))
		if err != nil {
			return Result{}, err
		}
		if bytes.Equal(stored, data) {
			return Result{}, nil
		}
		return Result{}, fmt.Errorf("%s: %w", key.ID, port.ErrConflict)
	}
	if len(keys) >= d.Max && !key.At.After(keys[d.Max-1].At) {
		return Result{}, fmt.Errorf("%s is older than the %d retained entries", key.ID, d.Max)
	}
	if err := os.MkdirAll(d.Path, 0o700); err != nil {
		return Result{}, err
	}
	if err := atomicfile.Write(filepath.Join(d.Path, key.name()), data, 0o600); err != nil {
		return Result{}, err
	}
	result := Result{Added: true}
	for i := d.Max - 1; i < len(keys); i++ {
		if err := d.Remove(keys[i]); err != nil {
			return result, err
		}
		result.Removed = append(result.Removed, keys[i])
	}
	return result, nil
}

// Remove deletes an entry. A missing entry is not an error.
func (d Dir) Remove(key Key) error {
	err := atomicfile.Remove(filepath.Join(d.Path, key.name()))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// RemoveID deletes one entry, or everything it ever stored when id is empty.
// Unrelated files stay.
func (d Dir) RemoveID(id string) (removed int, err error) {
	keys, err := d.Keys()
	if err != nil {
		return 0, err
	}
	for _, key := range keys {
		if id != "" && key.ID != id {
			continue
		}
		if err := d.Remove(key); err != nil {
			return removed, err
		}
		removed++
	}
	if id == "" {
		if err := atomicfile.RemoveLeftovers(d.Path); err != nil {
			return removed, err
		}
		os.Remove(d.Path) // fails when unrelated files are left
	}
	return removed, nil
}

// Size returns the file size of an entry, or 0 when it is gone.
func (d Dir) Size(key Key) int64 {
	info, err := os.Stat(filepath.Join(d.Path, key.name()))
	if err != nil {
		return 0
	}
	return info.Size()
}

// Read decodes one entry. An undecodable one returns a port.DamagedError.
func Read[T any](d Dir, key Key) (T, error) {
	var value T
	path := filepath.Join(d.Path, key.name())
	data, err := atomicfile.Read(path)
	if err != nil {
		return value, err
	}
	if json.Unmarshal(data, &value) != nil {
		return value, &port.DamagedError{Entries: []port.DamagedEntry{{ID: key.ID, Path: path}}}
	}
	return value, nil
}

// Load decodes up to limit entries, newest first. A limit of 0 means all.
// Damaged entries are skipped, kept on disk and returned as a DamagedError
// beside the readable ones.
func Load[T any](ctx context.Context, d Dir, limit int) ([]T, error) {
	return LoadValid(ctx, d, limit, func(T) bool { return true })
}

// LoadValid is Load for entries that can be readable but unusable. Those count
// as damaged.
func LoadValid[T any](ctx context.Context, d Dir, limit int, valid func(T) bool) ([]T, error) {
	keys, err := d.Keys()
	if err != nil {
		return nil, err
	}
	if limit == 0 {
		limit = len(keys)
	}
	out := make([]T, 0, min(limit, len(keys)))
	damaged := &port.DamagedError{}
	for _, key := range keys {
		if len(out) == limit {
			break
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		value, err := Read[T](d, key)
		if errors.Is(err, os.ErrNotExist) {
			continue // removed by retention in another process
		}
		if one, ok := err.(*port.DamagedError); ok {
			damaged.Entries = append(damaged.Entries, one.Entries...)
			continue
		}
		if err != nil {
			return nil, err
		}
		if !valid(value) {
			damaged.Entries = append(damaged.Entries, port.DamagedEntry{ID: key.ID, Path: filepath.Join(d.Path, key.name())})
			continue
		}
		out = append(out, value)
	}
	if len(damaged.Entries) > 0 {
		return out, damaged
	}
	return out, nil
}

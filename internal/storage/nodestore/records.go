package nodestore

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

const recordTime = "20060102T150405.000000000Z"

var recordName = regexp.MustCompile(`^([0-9]{8}T[0-9]{6}\.[0-9]{9}Z)-([a-z]+-[0-9a-f]{32})\.json$`)

// records is a directory with one immutable JSON file per entry. The UTC time
// and ID in each name allow ordering and duplicate checks without opening files.
type records struct {
	dir string
	max int
}

type recordKey struct {
	at time.Time
	id string
}

func (k recordKey) name() string { return k.at.UTC().Format(recordTime) + "-" + k.id + ".json" }

// keys returns entries newest first. Unrelated files are ignored.
func (r records) keys() ([]recordKey, error) {
	entries, err := os.ReadDir(r.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]recordKey, 0, len(entries))
	for _, e := range entries {
		m := recordName.FindStringSubmatch(e.Name())
		if m == nil || !e.Type().IsRegular() {
			continue
		}
		at, err := time.Parse(recordTime, m[1])
		if err != nil {
			continue
		}
		out = append(out, recordKey{at: at, id: m[2]})
	}
	slices.Reverse(out)
	return out, nil
}

// add stores value once and reports how many old entries it removed. The caller
// holds the store lock.
func (r records) add(ctx context.Context, key recordKey, value any) (added bool, removed int, err error) {
	if err := ctx.Err(); err != nil {
		return false, 0, err
	}
	data, err := json.Marshal(value)
	if err != nil {
		return false, 0, err
	}
	data = append(data, '\n')
	keys, err := r.keys()
	if err != nil {
		return false, 0, err
	}
	for _, existing := range keys {
		if existing.id != key.id {
			continue
		}
		stored, err := atomicfile.Read(filepath.Join(r.dir, existing.name()))
		if err != nil {
			return false, 0, err
		}
		if bytes.Equal(stored, data) {
			return false, 0, nil
		}
		return false, 0, fmt.Errorf("%s: %w", key.id, port.ErrConflict)
	}
	if len(keys) >= r.max && !key.at.After(keys[r.max-1].at) {
		return false, 0, fmt.Errorf("%s is older than the %d retained entries", key.id, r.max)
	}
	if err := os.MkdirAll(r.dir, 0o700); err != nil {
		return false, 0, err
	}
	if err := atomicfile.Write(filepath.Join(r.dir, key.name()), data, 0o600); err != nil {
		return false, 0, err
	}
	for i := r.max - 1; i < len(keys); i++ {
		if err := atomicfile.Remove(filepath.Join(r.dir, keys[i].name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			return true, removed, err
		}
		removed++
	}
	return true, removed, nil
}

// remove deletes one entry, or everything it ever stored when id is empty.
// Unrelated files stay. The caller holds the store lock.
func (r records) remove(id string) (removed int, err error) {
	keys, err := r.keys()
	if err != nil {
		return 0, err
	}
	for _, key := range keys {
		if id != "" && key.id != id {
			continue
		}
		if err := atomicfile.Remove(filepath.Join(r.dir, key.name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			return removed, err
		}
		removed++
	}
	if id == "" {
		if err := atomicfile.RemoveLeftovers(r.dir); err != nil {
			return removed, err
		}
		os.Remove(r.dir) // fails when unrelated files are left
	}
	return removed, nil
}

// load decodes up to limit entries, newest first. A limit of 0 means all.
// Damaged entries are skipped, kept on disk and returned as a DamagedError.
func load[T any](ctx context.Context, r records, limit int) ([]T, error) {
	keys, err := r.keys()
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
		path := filepath.Join(r.dir, key.name())
		data, err := atomicfile.Read(path)
		if errors.Is(err, os.ErrNotExist) {
			continue // removed by retention in another process
		}
		if err != nil {
			return nil, err
		}
		var value T
		if json.Unmarshal(data, &value) != nil {
			damaged.Entries = append(damaged.Entries, port.DamagedEntry{ID: key.id, Path: path})
			continue
		}
		out = append(out, value)
	}
	if len(damaged.Entries) > 0 {
		return out, damaged
	}
	return out, nil
}

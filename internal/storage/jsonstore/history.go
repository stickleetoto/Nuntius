package jsonstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"nuntius/internal/core/model"
	"nuntius/internal/storage/atomicfile"
)

const historyCapacity = 100

var historyName = regexp.MustCompile(`^batch-[0-9]{8}T[0-9]{6}\.[0-9]{9}Z-[0-9]+\.json$`)

// Publish each batch independently so overlapping watches never rewrite
// one another's events. UTC filenames sort by observation time.
func (s *Store) Record(ctx context.Context, b model.WatchBatch) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(b.Events) == 0 {
		return nil
	}
	dir := filepath.Join(s.root, "history")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	prefix := "batch-" + b.ObservedAt.UTC().Format("20060102T150405.000000000Z") + "-"
	f, err := os.CreateTemp(dir, prefix+"*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(b)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), strings.TrimSuffix(f.Name(), ".tmp")+".json"); err != nil {
		return err
	}
	names, err := historyFiles(dir)
	if err != nil {
		return err
	}
	for i := historyCapacity; i < len(names); i++ {
		if err := atomicfile.Remove(filepath.Join(dir, names[i])); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func historyFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.Type().IsRegular() && historyName.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	slices.Reverse(names)
	return names, nil
}

func (s *Store) Recent(ctx context.Context, limit int) ([]model.WatchBatch, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit < 1 || limit > historyCapacity {
		return nil, fmt.Errorf("history limit must be 1 to %d", historyCapacity)
	}
	dir := filepath.Join(s.root, "history")
	names, err := historyFiles(dir)
	if err != nil {
		return nil, err
	}
	out := make([]model.WatchBatch, 0, limit)
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, err := atomicfile.Read(filepath.Join(dir, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		} // pruned by another watcher
		if err != nil {
			return nil, err
		}
		var batch model.WatchBatch
		if err := json.Unmarshal(data, &batch); err != nil {
			return nil, fmt.Errorf("decode history %q: %w", name, err)
		}
		out = append(out, batch)
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

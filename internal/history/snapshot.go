package history

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"

	"nuntius/internal/storage/backup"
	"nuntius/internal/storage/filelock"
)

// maintenance is held while files are replaced or removed, and while a backup
// copies them. Appending only makes files longer and does not need it.
func (s *Store) maintenance(ctx context.Context) (func(), error) {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return nil, err
	}
	return filelock.Acquire(ctx, filepath.Join(s.dir, "maintenance.lock"))
}

// Snapshot lists the files of all devices as they are at one moment. Writers
// wait only while it lists them. The caller copies the files and then calls
// release; until then nothing is summarized or removed.
func (s *Store) Snapshot(ctx context.Context) (files []backup.File, release func(), err error) {
	release, err = s.maintenance(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer func() {
		if err != nil {
			release()
		}
	}()
	nodes, err := s.Nodes()
	if err != nil {
		return nil, nil, err
	}
	for _, id := range nodes {
		unlock, err := s.lock(ctx, id)
		if err != nil {
			return nil, nil, err
		}
		defer unlock()
	}
	policy, err := os.ReadFile(filepath.Join(s.dir, "policy.json"))
	if err == nil {
		files = append(files, backup.File{Name: "policy.json", Data: policy, Size: int64(len(policy))})
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, err
	}
	for _, id := range nodes {
		for _, kind := range []Kind{Measurements, Observations, Changes, Summaries} {
			dir := filepath.Join(s.dir, id, string(kind))
			entries, err := os.ReadDir(dir)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, nil, err
			}
			for _, e := range entries {
				info, err := e.Info()
				if err != nil {
					return nil, nil, err
				}
				if info.Mode().IsRegular() {
					files = append(files, backup.File{Name: path.Join(id, string(kind), e.Name()), Path: filepath.Join(dir, e.Name()), Size: info.Size()})
				}
			}
		}
	}
	return files, release, nil
}

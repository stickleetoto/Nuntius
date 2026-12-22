// Package filelock serializes read-modify-write cycles between processes.
// The operating system releases a lock when its holder exits, so a crash
// cannot leave a stale one behind.
package filelock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

var errBusy = errors.New("lock is held")

const retryDelay = 20 * time.Millisecond

// Acquire waits for an exclusive lock on path until ctx ends. The lock file is
// kept after release because deleting it would let two holders lock different inodes.
func Acquire(ctx context.Context, path string) (release func(), err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err := tryLock(f)
		if err == nil {
			return func() {
				unlock(f)
				f.Close()
			}, nil
		}
		if !errors.Is(err, errBusy) {
			f.Close()
			return nil, fmt.Errorf("lock %s: %w", filepath.Base(path), err)
		}
		timer := time.NewTimer(retryDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			f.Close()
			return nil, fmt.Errorf("another Nuntius process holds %s: %w", filepath.Base(path), ctx.Err())
		case <-timer.C:
		}
	}
}

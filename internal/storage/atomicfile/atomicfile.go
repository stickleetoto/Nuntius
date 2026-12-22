// Package atomicfile publishes small state files without exposing partial writes.
package atomicfile

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// Read returns the contents of a state file that another process may be
// replacing at the same moment.
func Read(path string) ([]byte, error) {
	var data []byte
	err := retry(func() (err error) {
		data, err = os.ReadFile(path)
		return err
	})
	return data, err
}

// Remove deletes a state file that another process may be reading.
func Remove(path string) error { return retry(func() error { return os.Remove(path) }) }

func rename(from, to string) error { return retry(func() error { return os.Rename(from, to) }) }

// Windows refuses to replace or delete a file while any process has it open,
// and to open one that is being replaced. Such conflicts last milliseconds, but
// look the same as missing permissions, so waiting is bounded.
const retryFor = 1500 * time.Millisecond

func retry(operation func() error) error {
	deadline := time.Now().Add(retryFor)
	for {
		err := operation()
		if err == nil || !inUse(err) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func inUse(err error) bool {
	const accessDenied, sharingViolation = syscall.Errno(5), syscall.Errno(32)
	return runtime.GOOS == "windows" && (errors.Is(err, accessDenied) || errors.Is(err, sharingViolation))
}

// Write replaces path only after data is complete and flushed. A crash leaves
// either the previous file or the new one, never a truncated mix.
func Write(path string, data []byte, perm os.FileMode) error {
	tmp, err := stage(path, data, perm)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	if err := rename(tmp, path); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}

// Create publishes path only when it does not exist yet. It returns an error
// matching fs.ErrExist otherwise.
func Create(path string, data []byte, perm os.FileMode) error {
	if _, err := os.Lstat(path); err == nil {
		return &fs.PathError{Op: "create", Path: path, Err: fs.ErrExist}
	}
	tmp, err := stage(path, data, perm)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	// A hard link fails if the name was taken after the check above.
	if err := os.Link(tmp, path); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return &fs.PathError{Op: "create", Path: path, Err: fs.ErrExist}
		}
		// FAT and exFAT volumes, common on USB sticks, have no hard links.
		if _, statErr := os.Lstat(path); statErr == nil {
			return &fs.PathError{Op: "create", Path: path, Err: fs.ErrExist}
		}
		if err := rename(tmp, path); err != nil {
			return err
		}
	}
	return syncDir(filepath.Dir(path))
}

// tempPrefix ties a temporary file to its target. It has a fixed length because
// a name derived from a long target could exceed the filesystem limit.
func tempPrefix(path string) string {
	sum := sha256.Sum256([]byte(filepath.Base(path)))
	return ".nuntius-" + hex.EncodeToString(sum[:8]) + "-"
}

var tempName = regexp.MustCompile(`^\.nuntius-[0-9a-f]{16}-[0-9]+\.tmp$`)

// staleAfter is far longer than any write takes, so a live one is never hit.
const staleAfter = time.Hour

// RemoveStale deletes what killed writers left in a directory that belongs to
// Nuntius. Elsewhere, Write and Create clean up for their own target only.
func RemoveStale(dir string) { removeStale(dir, "") }

// RemoveLeftovers deletes every temporary file in dir. Only a caller that keeps
// writers out may use it.
func RemoveLeftovers(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, e := range entries {
		if !tempName.MatchString(e.Name()) || !e.Type().IsRegular() {
			continue
		}
		if err := Remove(filepath.Join(dir, e.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// removeStale is best effort: a leftover must not stop the write that follows.
func removeStale(dir, prefix string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), prefix) || !tempName.MatchString(e.Name()) || !e.Type().IsRegular() {
			continue
		}
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > staleAfter {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

func stage(path string, data []byte, perm os.FileMode) (string, error) {
	removeStale(filepath.Dir(path), tempPrefix(path))
	f, err := os.CreateTemp(filepath.Dir(path), tempPrefix(path)+"*.tmp")
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(perm)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// syncDir makes the rename durable. Windows has no directory handle to flush.
func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	// Some network and FUSE filesystems reject fsync on directories. The file
	// contents are already flushed, so this is best effort.
	_ = d.Sync()
	return nil
}

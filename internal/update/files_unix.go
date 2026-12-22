//go:build !windows

package update

import (
	"os"
	"syscall"
)

// FreeSpace returns the bytes that this user can still write below dir.
func FreeSpace(dir string) (uint64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(dir, &stat); err != nil {
		return 0, err
	}
	return stat.Bavail * uint64(stat.Bsize), nil
}

// matchOwner gives a restored file to the owner of its directory. Otherwise
// root would leave files that the service account cannot read.
func matchOwner(path, dir string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	owner := info.Sys().(*syscall.Stat_t)
	return os.Chown(path, int(owner.Uid), int(owner.Gid))
}

func replace(target, staged string) error { return os.Rename(staged, target) }

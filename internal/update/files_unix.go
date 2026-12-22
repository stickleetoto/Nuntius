//go:build !windows

package update

import (
	"fmt"
	"os"
	"path/filepath"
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

// elevated reports whether this process can change files of the system.
func elevated() bool { return os.Geteuid() == 0 }

// protect has nothing to do: the modes keep other accounts out.
func protect(string) error { return nil }

// onlyAdministrators fails when an account other than root could change or
// replace path.
func onlyAdministrators(path string) error {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	for {
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		owner := info.Sys().(*syscall.Stat_t)
		// Nobody but the owner can replace an entry of a sticky directory.
		open := info.Mode().Perm()&0o002 != 0 || info.Mode().Perm()&0o020 != 0 && owner.Gid != 0
		if owner.Uid != 0 || open && info.Mode()&os.ModeSticky == 0 {
			return fmt.Errorf("accounts other than root can change %s", path)
		}
		if filepath.Dir(path) == path {
			return nil
		}
		path = filepath.Dir(path)
	}
}

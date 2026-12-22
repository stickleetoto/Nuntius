//go:build !windows

package osservice

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"
)

// checkProgram refuses a program that somebody other than root can replace,
// because a service of the machine would run the replacement.
func checkProgram(program string) error {
	resolved, err := filepath.EvalSymlinks(program)
	if err != nil {
		return err
	}
	for _, path := range slices.Compact([]string{program, resolved}) {
		if err := checkReplaceable(path, 0); err != nil {
			return err
		}
	}
	return nil
}

// checkReplaceable accepts only root and owner on the whole path.
func checkReplaceable(program string, owner uint32) error {
	for path := program; ; path = filepath.Dir(path) {
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return fmt.Errorf("cannot read the owner of %s", path)
		}
		// The mode of a link means nothing. Its folder protects it.
		open := info.Mode()&os.ModeSymlink == 0 && (info.Mode()&0o002 != 0 || info.Mode()&0o020 != 0 && stat.Gid != 0)
		// In a folder like /tmp only the owner of an entry can replace it.
		if info.IsDir() && path != filepath.Dir(program) && info.Mode()&os.ModeSticky != 0 {
			open = false
		}
		if open || stat.Uid != 0 && stat.Uid != owner {
			return fmt.Errorf("others than root can change %s (mode %s, owner %d), so the system service could run another program: correct the rights or install it with: sudo install -m 0755 nuntius /usr/local/bin/", path, info.Mode(), stat.Uid)
		}
		if path == filepath.Dir(path) {
			return nil
		}
	}
}

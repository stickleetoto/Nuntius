package update

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

var getDiskFreeSpace = syscall.NewLazyDLL("kernel32.dll").NewProc("GetDiskFreeSpaceExW")

// FreeSpace returns the bytes that this user can still write below dir.
func FreeSpace(dir string) (uint64, error) {
	path, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return 0, err
	}
	var free uint64
	if ok, _, err := getDiskFreeSpace.Call(uintptr(unsafe.Pointer(path)), uintptr(unsafe.Pointer(&free)), 0, 0); ok == 0 {
		return 0, err
	}
	return free, nil
}

// matchOwner has nothing to do: a new file inherits the rights of its directory.
func matchOwner(string, string) error { return nil }

// replace moves the installed program aside first, because Windows does not
// overwrite a running one.
func replace(target, staged string) error {
	aside, err := asideName(target)
	if err != nil {
		return err
	}
	moved := true
	if err := os.Rename(target, aside); errors.Is(err, os.ErrNotExist) {
		moved = false
	} else if err != nil {
		return err
	}
	if err := os.Rename(staged, target); err != nil {
		if moved {
			err = errors.Join(err, os.Rename(aside, target))
		}
		return err
	}
	// This fails while the old program still runs. The next update removes it.
	_ = os.Remove(aside)
	return nil
}

func asideName(target string) (string, error) {
	for i := range 10 {
		name := fmt.Sprintf("%s.old%d", target, i)
		if err := os.Remove(name); err == nil || errors.Is(err, os.ErrNotExist) {
			return name, nil
		}
	}
	return "", fmt.Errorf("too many old programs next to %s are still running", target)
}

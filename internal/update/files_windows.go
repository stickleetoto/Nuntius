package update

import (
	"errors"
	"fmt"
	"os"
	"regexp"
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

var (
	advapi32           = syscall.NewLazyDLL("advapi32.dll")
	getNamedSecurity   = advapi32.NewProc("GetNamedSecurityInfoW")
	setFileSecurity    = advapi32.NewProc("SetFileSecurityW")
	descriptorToString = advapi32.NewProc("ConvertSecurityDescriptorToStringSecurityDescriptorW")
	stringToDescriptor = advapi32.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
	administratorsList = regexp.MustCompile(`^O:(BA|SY)D:[A-Z]*(\(A;[A-Z]*;[^;()]*;;;(BA|SY)\))+$`)
)

const (
	fileObject          = 1
	ownerInformation    = 0x1
	aclInformation      = 0x4
	protectedACL        = 0x80000000
	tokenElevation      = 20
	administratorsOwned = "O:BAD:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)"
)

// elevated reports whether this process can change files of the system.
func elevated() bool {
	token, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return false
	}
	defer token.Close()
	var value, size uint32
	err = syscall.GetTokenInformation(token, tokenElevation, (*byte)(unsafe.Pointer(&value)), uint32(unsafe.Sizeof(value)), &size)
	return err == nil && value != 0
}

// protect gives a file of an elevated backup to the administrators. The same user must
// not be able to change it without a prompt.
func protect(path string) error {
	if !elevated() {
		return nil
	}
	return secure(path, administratorsOwned, ownerInformation|aclInformation|protectedACL)
}

func secure(path, description string, information uintptr) error {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	text, err := syscall.UTF16PtrFromString(description)
	if err != nil {
		return err
	}
	var descriptor uintptr
	if ok, _, err := stringToDescriptor.Call(uintptr(unsafe.Pointer(text)), 1, uintptr(unsafe.Pointer(&descriptor)), 0); ok == 0 {
		return err
	}
	defer syscall.LocalFree(syscall.Handle(descriptor))
	if ok, _, err := setFileSecurity.Call(uintptr(unsafe.Pointer(name)), information, descriptor); ok == 0 {
		return fmt.Errorf("protect %s: %w", path, err)
	}
	return nil
}

// onlyAdministrators fails when an account other than the administrators and
// the system owns path or has any right to it.
func onlyAdministrators(path string) error {
	description, err := describe(path)
	if err != nil {
		return err
	}
	if !administratorsList.MatchString(description) {
		return fmt.Errorf("accounts other than the administrators can change %s", path)
	}
	return nil
}

// describe returns the owner and the access list in the format SDDL.
func describe(path string) (string, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	var descriptor uintptr
	if code, _, _ := getNamedSecurity.Call(uintptr(unsafe.Pointer(name)), fileObject, ownerInformation|aclInformation, 0, 0, 0, 0, uintptr(unsafe.Pointer(&descriptor))); code != 0 {
		return "", fmt.Errorf("access list of %s: %w", path, syscall.Errno(code))
	}
	defer syscall.LocalFree(syscall.Handle(descriptor))
	var text *uint16
	var length uint32
	if ok, _, err := descriptorToString.Call(descriptor, 1, ownerInformation|aclInformation, uintptr(unsafe.Pointer(&text)), uintptr(unsafe.Pointer(&length))); ok == 0 {
		return "", err
	}
	defer syscall.LocalFree(syscall.Handle(unsafe.Pointer(text)))
	return syscall.UTF16ToString(unsafe.Slice(text, length)), nil
}

package osservice

import (
	"context"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unsafe"
)

var (
	kernel32                = syscall.NewLazyDLL("kernel32.dll")
	createDirectory         = kernel32.NewProc("CreateDirectoryW")
	getFinalPathName        = kernel32.NewProc("GetFinalPathNameByHandleW")
	convertDescriptor       = advapi32.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
	getSecurityInfo         = advapi32.NewProc("GetSecurityInfo")
	setKernelObjectSecurity = advapi32.NewProc("SetKernelObjectSecurity")
	getAce                  = advapi32.NewProc("GetAce")
)

const (
	systemSID         = "S-1-5-18"
	administratorsSID = "S-1-5-32-544"
	installerSID      = "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"

	// These stand for the owner, who is checked by himself.
	creatorOwnerSID = "S-1-3-0"
	ownerRightsSID  = "S-1-3-4"

	ownerInformation = 1
	daclInformation  = 4

	readControl = 0x20000
	writeDAC    = 0x40000
	writeOwner  = 0x80000

	readAttributes = 0x80
	reparsePoint   = 0x400
)

// serviceFolders are the parts of the state directory that a service changes.
// Both write to logs, which holds no keys.
var serviceFolders = map[string][]string{
	Agent: {"agent", "node", "checks", "logs"},
	Hub:   {"hub", "logs"},
}

// accountSID accepts a service account or, like icacls, a SID after an asterisk.
// Windows derives the SID of a service from its name, so it needs no lookup.
func accountSID(account string) string {
	name, ok := strings.CutPrefix(account, `NT SERVICE\`)
	if !ok {
		return strings.TrimPrefix(account, "*")
	}
	encoded := syscall.StringToUTF16(strings.ToUpper(name))
	raw := make([]byte, 0, 2*len(encoded))
	for _, unit := range encoded[:len(encoded)-1] {
		raw = binary.LittleEndian.AppendUint16(raw, unit)
	}
	sum := sha1.Sum(raw)
	sid := "S-1-5-80"
	for i := 0; i < len(sum); i += 4 {
		sid += fmt.Sprintf("-%d", binary.LittleEndian.Uint32(sum[i:]))
	}
	return sid
}

func currentUserSID() (string, error) {
	token, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return "", err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return "", err
	}
	return user.User.Sid.String()
}

func accountName(sid string) string {
	if parsed, err := syscall.StringToSid(sid); err == nil {
		if name, domain, _, err := parsed.LookupAccount(""); err == nil {
			return strings.TrimPrefix(domain+`\`+name, `\`)
		}
	}
	return sid
}

// stateFolder describes who may use the state directory of the services.
type stateFolder struct {
	home string
	// owner gets everything that a trusted account other than SYSTEM owns.
	owner   string
	trusted []string
	// everywhere may change everything, folders only the named parts.
	everywhere []string
	folders    map[string][]string
	change     string
}

// protectHome gives the state directory to administrators and lets each account
// change only the folders of its service. An account that belongs to no service
// may change everything. Every local user can create folders in ProgramData, so
// content of others is refused and all existing rights are replaced.
func protectHome(ctx context.Context, home string, accounts ...string) error {
	me, err := currentUserSID()
	if err != nil {
		return err
	}
	return newStateFolder(home, administratorsSID, me, accounts).protect(ctx)
}

func newStateFolder(home, owner, me string, accounts []string) stateFolder {
	const modify = "0x1301bf"
	s := stateFolder{home: filepath.Clean(home), owner: owner, change: modify, folders: map[string][]string{}, trusted: []string{systemSID, administratorsSID, me}}
	for _, role := range Roles {
		s.trusted = append(s.trusted, accountSID(windowsAccount(role)))
	}
	for _, account := range accounts {
		sid, known := accountSID(account), false
		for _, role := range Roles {
			if account == windowsAccount(role) {
				s.folders[sid], known = serviceFolders[role], true
			}
		}
		if !known {
			s.everywhere = append(s.everywhere, sid)
		}
	}
	return s
}

func (s stateFolder) protect(ctx context.Context) error {
	if err := makeDirectory(s.home, "O:"+s.owner+s.rights("", true)); err != nil {
		return fmt.Errorf("create %s: %w", s.home, err)
	}
	return s.secure(ctx, "", "")
}

// rights returns the access list of a file or folder. relative is empty for the
// state directory itself. Below it, entries are marked as inherited.
func (s stateFolder) rights(relative string, dir bool) string {
	const full, list = "FA", "0x1200a9"
	control, all := "D:P", "OICI"
	if relative != "" {
		control, all = "D:ARAI", "ID"
		if dir {
			all = "OICIID"
		}
	}
	top, _, below := strings.Cut(relative, `\`)
	var explicit, inherited strings.Builder
	entry := func(b *strings.Builder, flags, mask, sid string) { fmt.Fprintf(b, "(A;%s;%s;;;%s)", flags, mask, sid) }
	entry(&inherited, all, full, systemSID)
	entry(&inherited, all, full, administratorsSID)
	for _, sid := range s.everywhere {
		entry(&inherited, all, s.change, sid)
	}
	for _, sid := range sortedKeys(s.folders) {
		mine := slices.ContainsFunc(s.folders[sid], func(name string) bool { return strings.EqualFold(name, top) })
		switch {
		case relative == "":
			entry(&explicit, "", list, sid)
		case mine && below:
			entry(&inherited, all, s.change, sid)
		case mine && dir:
			entry(&explicit, "OICI", s.change, sid)
		}
	}
	return control + explicit.String() + inherited.String()
}

func sortedKeys(m map[string][]string) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

// secure checks and changes one entry through a single handle, then goes on
// with its children. parent is the real path of the folder above. It exposes a
// folder that somebody replaced with a link in the meantime.
func (s stateFolder) secure(ctx context.Context, relative, parent string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	path := filepath.Join(s.home, relative)
	handle, info, err := openItself(path, syscall.FILE_LIST_DIRECTORY|readAttributes|readControl|writeDAC|writeOwner)
	if errors.Is(err, os.ErrNotExist) && relative != "" {
		return nil // a temporary file of a running service
	}
	if err != nil {
		return fmt.Errorf("protect %s: %w", path, err)
	}
	file := os.NewFile(uintptr(handle), path)
	defer file.Close()
	dir := info.FileAttributes&syscall.FILE_ATTRIBUTE_DIRECTORY != 0
	real, err := finalPath(handle)
	if err != nil {
		return err
	}
	switch {
	case info.FileAttributes&reparsePoint != 0,
		relative != "" && !strings.EqualFold(real, parent+`\`+filepath.Base(path)):
		return fmt.Errorf("%s is a link: remove it and run this again", path)
	case relative == "" && !dir:
		return fmt.Errorf("%s is not a folder", path)
	}
	owner, _, err := security(handle)
	if err != nil {
		return fmt.Errorf("read the owner of %s: %w", path, err)
	}
	if !slices.Contains(s.trusted, owner) {
		return fmt.Errorf("%s belongs to %s, who may have prepared it: rename %s, run this again and copy only files that you know into the new folder", path, accountName(owner), s.home)
	}
	descriptor, parts := s.rights(relative, dir), uintptr(daclInformation)
	if owner != s.owner && owner != systemSID {
		descriptor, parts = "O:"+s.owner+descriptor, parts|ownerInformation
	}
	if err := setSecurity(handle, parts, descriptor); err != nil {
		return fmt.Errorf("protect %s: %w", path, err)
	}
	if !dir {
		return nil
	}
	if relative == "" {
		for _, sid := range sortedKeys(s.folders) {
			for _, name := range s.folders[sid] {
				if err := makeDirectory(filepath.Join(s.home, name), "O:"+s.owner+s.rights(name, true)); err != nil {
					return fmt.Errorf("create %s: %w", name, err)
				}
			}
		}
	}
	entries, err := file.ReadDir(-1)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := s.secure(ctx, filepath.Join(relative, entry.Name()), real); err != nil {
			return err
		}
	}
	return nil
}

func parseDescriptor(text string) (descriptor unsafe.Pointer, release func(), err error) {
	pointer, err := syscall.UTF16PtrFromString(text)
	if err != nil {
		return nil, nil, err
	}
	if _, err := call("read the access rights", convertDescriptor, uintptr(unsafe.Pointer(pointer)), 1, uintptr(unsafe.Pointer(&descriptor)), 0); err != nil {
		return nil, nil, err
	}
	return descriptor, func() { syscall.LocalFree(syscall.Handle(uintptr(descriptor))) }, nil
}

// makeDirectory creates a folder with its final rights or keeps an existing one.
func makeDirectory(path, rights string) error {
	descriptor, release, err := parseDescriptor(rights)
	if err != nil {
		return err
	}
	defer release()
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	attributes := syscall.SecurityAttributes{SecurityDescriptor: uintptr(descriptor)}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	_, err = call("create the folder", createDirectory, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&attributes)))
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	return err
}

// openItself opens a link instead of its target.
func openItself(path string, access uint32) (syscall.Handle, syscall.ByHandleFileInformation, error) {
	var info syscall.ByHandleFileInformation
	name, err := syscall.UTF16PtrFromString(`\\?\` + path)
	if err != nil {
		return 0, info, err
	}
	const share = syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE | syscall.FILE_SHARE_DELETE
	handle, err := syscall.CreateFile(name, access, share, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS|syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return 0, info, err
	}
	if err := syscall.GetFileInformationByHandle(handle, &info); err != nil {
		syscall.CloseHandle(handle)
		return 0, info, err
	}
	return handle, info, nil
}

func finalPath(handle syscall.Handle) (string, error) {
	buffer := make([]uint16, 32<<10)
	if _, err := call("read the path", getFinalPathName, uintptr(handle), uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)), 0); err != nil {
		return "", err
	}
	return syscall.UTF16ToString(buffer), nil
}

func setSecurity(handle syscall.Handle, parts uintptr, text string) error {
	descriptor, release, err := parseDescriptor(text)
	if err != nil {
		return err
	}
	defer release()
	// Unlike SetSecurityInfo this never touches the children by itself.
	_, err = call("change the access rights", setKernelObjectSecurity, uintptr(handle), parts, uintptr(descriptor))
	return err
}

// permission is an entry that allows something on the object itself.
type permission struct {
	sid  string
	mask uint32
}

func security(handle syscall.Handle) (owner string, allowed []permission, err error) {
	const fileObject = 1
	var sid *syscall.SID
	var list, descriptor unsafe.Pointer
	code, _, _ := getSecurityInfo.Call(uintptr(handle), fileObject, ownerInformation|daclInformation,
		uintptr(unsafe.Pointer(&sid)), 0, uintptr(unsafe.Pointer(&list)), 0, uintptr(unsafe.Pointer(&descriptor)))
	if code != 0 {
		return "", nil, syscall.Errno(code)
	}
	defer syscall.LocalFree(syscall.Handle(uintptr(descriptor)))
	if owner, err = sid.String(); err != nil {
		return "", nil, err
	}
	if list == nil {
		return owner, []permission{{"S-1-1-0", ^uint32(0)}}, nil // no list allows everything to everyone
	}
	count := (*struct{ revision, size, count uint16 })(list).count
	for i := range uintptr(count) {
		var entry *struct {
			kind, flags byte
			size        uint16
			mask        uint32
			sid         [68]byte
		}
		if _, err := call("read the access rights", getAce, uintptr(list), i, uintptr(unsafe.Pointer(&entry))); err != nil {
			return "", nil, err
		}
		const allow, allowCallback, inheritOnly = 0, 9, 8
		if entry.kind != allow && entry.kind != allowCallback || entry.flags&inheritOnly != 0 {
			continue
		}
		name, err := (*syscall.SID)(unsafe.Pointer(&entry.sid)).String()
		if err != nil {
			return "", nil, err
		}
		allowed = append(allowed, permission{name, entry.mask})
	}
	return owner, allowed, nil
}

// checkProgram refuses a program that somebody without administrator rights
// can replace, because a service of the machine would run the replacement.
func checkProgram(program string) error {
	me, err := currentUserSID()
	if err != nil {
		return err
	}
	trusted := []string{systemSID, administratorsSID, installerSID, me, creatorOwnerSID, ownerRightsSID}
	resolved, err := filepath.EvalSymlinks(program)
	if err != nil {
		return err
	}
	for _, path := range slices.Compact([]string{program, resolved}) {
		if err := checkReplaceable(path, trusted); err != nil {
			return err
		}
	}
	return nil
}

func checkReplaceable(program string, trusted []string) error {
	const (
		remove, deleteChild = 0x10000, 0x40
		write, appendData   = 0x2, 0x4 // for a folder: add a file, add a folder
		genericAll          = 0x10000000
		genericWrite        = 0x40000000
	)
	takeOver := uint32(remove | writeDAC | writeOwner | genericAll)
	mask := takeOver | write | appendData | genericWrite
	for path := program; ; path = filepath.Dir(path) {
		handle, _, err := openItself(path, readControl|readAttributes)
		if err != nil {
			return fmt.Errorf("check who can replace %s: %w", path, err)
		}
		owner, allowed, err := security(handle)
		syscall.CloseHandle(handle)
		if err != nil {
			return fmt.Errorf("check who can replace %s: %w", path, err)
		}
		for _, p := range append(allowed, permission{owner, writeDAC}) {
			if p.mask&mask != 0 && !slices.Contains(trusted, p.sid) {
				return fmt.Errorf(`%s can change %s, so the service could run another program: copy nuntius.exe to C:\Program Files\Nuntius first`, accountName(p.sid), path)
			}
		}
		switch path {
		case filepath.Dir(path):
			return nil
		case program:
			mask |= deleteChild // a library next to the program would be loaded
		default:
			mask = takeOver | deleteChild
		}
	}
}

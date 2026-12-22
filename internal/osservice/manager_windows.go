package osservice

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"
)

var (
	advapi32               = syscall.NewLazyDLL("advapi32.dll")
	openSCManager          = advapi32.NewProc("OpenSCManagerW")
	createService          = advapi32.NewProc("CreateServiceW")
	openService            = advapi32.NewProc("OpenServiceW")
	closeServiceHandle     = advapi32.NewProc("CloseServiceHandle")
	changeServiceConfig    = advapi32.NewProc("ChangeServiceConfigW")
	changeServiceConfig2   = advapi32.NewProc("ChangeServiceConfig2W")
	queryServiceConfig     = advapi32.NewProc("QueryServiceConfigW")
	queryServiceStatusEx   = advapi32.NewProc("QueryServiceStatusEx")
	startService           = advapi32.NewProc("StartServiceW")
	controlService         = advapi32.NewProc("ControlService")
	deleteService          = advapi32.NewProc("DeleteService")
	regSetValueEx          = advapi32.NewProc("RegSetValueExW")
	startServiceDispatcher = advapi32.NewProc("StartServiceCtrlDispatcherW")
	registerServiceHandler = advapi32.NewProc("RegisterServiceCtrlHandlerExW")
	setServiceStatus       = advapi32.NewProc("SetServiceStatus")
)

const (
	scmConnect       = 0x0001
	scmCreateService = 0x0002

	serviceQueryConfig  = 0x0001
	serviceChangeConfig = 0x0002
	serviceQueryStatus  = 0x0004
	serviceStart        = 0x0010
	serviceStop         = 0x0020
	deleteAccess        = 0x10000

	serviceOwnProcess  = 0x10
	serviceAutoStart   = 2
	serviceDemandStart = 3
	serviceErrorNormal = 1
	serviceNoChange    = 0xffffffff

	configDescription    = 1
	configFailureActions = 2
	configDelayedStart   = 3
	configPrivileges     = 6

	stateStopped      = 1
	stateStartPending = 2
	stateStopPending  = 3
	stateRunning      = 4

	controlStop = 1

	errorAccessDenied     = syscall.Errno(5)
	errorServiceMissing   = syscall.Errno(1060)
	errorServiceNotActive = syscall.Errno(1062)
	errorNotAService      = syscall.Errno(1063)
	errorServiceSpecific  = syscall.Errno(1066)
	errorServiceExists    = syscall.Errno(1073)
)

type serviceStatus struct {
	serviceType, state, accepted, exitCode, specificExitCode, checkPoint, waitHint uint32
}

type serviceStatusProcess struct {
	serviceStatus
	pid, flags uint32
}

type windowsManager struct{}

// New returns the Service Control Manager. Windows has no services per user,
// so both scopes mean the machine.
func New(bool) (Manager, error) { return windowsManager{}, nil }

// SystemHome is the state directory of services.
func SystemHome() string {
	data := os.Getenv("ProgramData")
	if data == "" {
		data = `C:\ProgramData`
	}
	return filepath.Join(data, "Nuntius")
}

func scmError(action string, err error) error {
	if errors.Is(err, errorAccessDenied) {
		return fmt.Errorf("%s: %w (run this from an elevated prompt)", action, err)
	}
	return fmt.Errorf("%s: %w", action, err)
}

// call keeps the memory behind converted pointers alive for the system call.
//
//go:uintptrescapes
func call(action string, proc *syscall.LazyProc, args ...uintptr) (uintptr, error) {
	result, _, err := proc.Call(args...)
	if result == 0 {
		return 0, scmError(action, err)
	}
	return result, nil
}

func closeHandle(handle uintptr) { closeServiceHandle.Call(handle) }

// open returns an error matching errorServiceMissing for an unknown service.
func open(role string, access uintptr) (uintptr, error) {
	manager, err := call("open the service manager", openSCManager, 0, 0, scmConnect)
	if err != nil {
		return 0, err
	}
	defer closeHandle(manager)
	name, err := syscall.UTF16PtrFromString(windowsName(role))
	if err != nil {
		return 0, err
	}
	service, err := call("open the "+role+" service", openService, manager, uintptr(unsafe.Pointer(name)), access)
	if errors.Is(err, errorServiceMissing) {
		return 0, fmt.Errorf("%w: %w", notRegistered(role), errorServiceMissing)
	}
	return service, err
}

func (windowsManager) Install(ctx context.Context, d Definition) (err error) {
	service, err := WindowsDefinition(d)
	if err != nil {
		return err
	}
	if err := checkProgram(d.Executable); err != nil {
		return err
	}
	manager, err := call("open the service manager", openSCManager, 0, 0, scmConnect|scmCreateService)
	if err != nil {
		return err
	}
	defer closeHandle(manager)
	pointers := make([]*uint16, 4)
	for i, text := range []string{service.Name, service.DisplayName, service.CommandLine, service.Account} {
		if pointers[i], err = syscall.UTF16PtrFromString(text); err != nil {
			return err
		}
	}
	handle, err := call("register the service", createService, manager,
		uintptr(unsafe.Pointer(pointers[0])), uintptr(unsafe.Pointer(pointers[1])),
		serviceChangeConfig|serviceStart|deleteAccess, serviceOwnProcess, serviceDemandStart, serviceErrorNormal,
		uintptr(unsafe.Pointer(pointers[2])), 0, 0, 0, uintptr(unsafe.Pointer(pointers[3])), 0)
	if errors.Is(err, errorServiceExists) {
		return alreadyRegistered(d.Role)
	}
	if err != nil {
		return err
	}
	defer closeHandle(handle)
	defer func() {
		if err != nil {
			deleteService.Call(handle)
		}
	}()
	if err := configure(handle, service); err != nil {
		return err
	}
	if err := setEnvironment(service); err != nil {
		return err
	}
	others, err := otherAccounts(d.Role)
	if err != nil {
		return err
	}
	return protectHome(ctx, d.Home, append(others, service.Account)...)
}

// otherAccounts lists the accounts of the registered services except role.
func otherAccounts(role string) ([]string, error) {
	var accounts []string
	for _, other := range Roles {
		if other == role {
			continue
		}
		handle, err := open(other, serviceQueryStatus)
		if errors.Is(err, errorServiceMissing) {
			continue
		}
		if err != nil {
			return nil, err
		}
		closeHandle(handle)
		accounts = append(accounts, windowsAccount(other))
	}
	return accounts, nil
}

func configure(handle uintptr, service WindowsService) error {
	set := func(level uintptr, info unsafe.Pointer) error {
		_, err := call("configure the service", changeServiceConfig2, handle, level, uintptr(info))
		return err
	}
	text, err := syscall.UTF16PtrFromString(service.Description)
	if err != nil {
		return err
	}
	if err := set(configDescription, unsafe.Pointer(&struct{ text *uint16 }{text})); err != nil {
		return err
	}
	// The last action repeats for every later crash.
	action := struct{ kind, milliseconds uint32 }{1, uint32(service.RestartSeconds) * 1000}
	failure := struct {
		resetSeconds    uint32
		reboot, command *uint16
		count           uint32
		actions         unsafe.Pointer
	}{86400, nil, nil, 1, unsafe.Pointer(&action)}
	if err := set(configFailureActions, unsafe.Pointer(&failure)); err != nil {
		return err
	}
	privileges := multiString(service.Privileges)
	return set(configPrivileges, unsafe.Pointer(&struct{ names *uint16 }{&privileges[0]}))
}

func multiString(values []string) []uint16 {
	var out []uint16
	for _, value := range values {
		out = append(out, syscall.StringToUTF16(value)...)
	}
	return append(out, 0)
}

func setEnvironment(service WindowsService) error {
	path, err := syscall.UTF16PtrFromString(`SYSTEM\CurrentControlSet\Services\` + service.Name)
	if err != nil {
		return err
	}
	var key syscall.Handle
	if err := syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, path, 0, syscall.KEY_SET_VALUE, &key); err != nil {
		return scmError("open the service key", err)
	}
	defer syscall.RegCloseKey(key)
	name, _ := syscall.UTF16PtrFromString("Environment")
	data := multiString(service.Environment)
	code, _, _ := regSetValueEx.Call(uintptr(key), uintptr(unsafe.Pointer(name)), 0, syscall.REG_MULTI_SZ, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)*2))
	if code != 0 {
		return scmError("set the service environment", syscall.Errno(code))
	}
	return nil
}

func (m windowsManager) Uninstall(ctx context.Context, role string) error {
	if err := m.Stop(ctx, role); err != nil {
		return err
	}
	handle, err := open(role, deleteAccess)
	if err != nil {
		return err
	}
	defer closeHandle(handle)
	if _, err = call("remove the service", deleteService, handle); err != nil {
		return err
	}
	home := SystemHome()
	if _, err := os.Lstat(home); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	others, err := otherAccounts(role)
	if err == nil {
		err = protectHome(ctx, home, others...)
	}
	if err != nil {
		return fmt.Errorf("the %s service is removed, but its account keeps its rights in the state directory: %w", role, err)
	}
	return nil
}

func setStartType(handle uintptr, kind uintptr) error {
	_, err := call("change the service", changeServiceConfig, handle, serviceNoChange, kind, serviceNoChange, 0, 0, 0, 0, 0, 0, 0)
	return err
}

func (windowsManager) Start(ctx context.Context, role string) error {
	handle, err := open(role, serviceStart|serviceQueryStatus|serviceChangeConfig)
	if err != nil {
		return err
	}
	defer closeHandle(handle)
	if err := setStartType(handle, serviceAutoStart); err != nil {
		return err
	}
	// Networks are rarely up when the first services start.
	delayed := uint32(1)
	if _, err := call("delay the service start", changeServiceConfig2, handle, configDelayedStart, uintptr(unsafe.Pointer(&delayed))); err != nil {
		return err
	}
	if status, err := query(handle); err != nil {
		return err
	} else if status.state == stateRunning {
		return nil
	}
	if _, err := call("start the service", startService, handle, 0, 0); err != nil {
		return err
	}
	status, err := waitWhile(ctx, handle, stateStartPending)
	if err == nil && status.state != stateRunning {
		err = fmt.Errorf("the %s service stopped with exit code %d", role, status.code())
	}
	return err
}

func (windowsManager) Stop(ctx context.Context, role string) error {
	handle, err := open(role, serviceStop|serviceQueryStatus|serviceChangeConfig)
	if err != nil {
		return err
	}
	defer closeHandle(handle)
	if err := setStartType(handle, serviceDemandStart); err != nil {
		return err
	}
	var status serviceStatus
	if _, err := call("stop the service", controlService, handle, controlStop, uintptr(unsafe.Pointer(&status))); err != nil {
		if errors.Is(err, errorServiceNotActive) {
			return nil
		}
		return err
	}
	final, err := waitWhile(ctx, handle, stateStopPending, stateRunning)
	if err == nil && final.state != stateStopped {
		err = fmt.Errorf("the %s service did not stop", role)
	}
	return err
}

func (s serviceStatus) code() int {
	if s.exitCode == uint32(errorServiceSpecific) {
		return int(s.specificExitCode)
	}
	return int(s.exitCode)
}

func query(handle uintptr) (serviceStatusProcess, error) {
	var status serviceStatusProcess
	var needed uint32
	_, err := call("read the service status", queryServiceStatusEx, handle, 0, uintptr(unsafe.Pointer(&status)), unsafe.Sizeof(status), uintptr(unsafe.Pointer(&needed)))
	return status, err
}

func waitWhile(ctx context.Context, handle uintptr, states ...uint32) (serviceStatusProcess, error) {
	for {
		status, err := query(handle)
		if err != nil {
			return status, err
		}
		waiting := false
		for _, state := range states {
			waiting = waiting || status.state == state
		}
		if !waiting {
			return status, nil
		}
		select {
		case <-ctx.Done():
			return status, fmt.Errorf("the service did not respond in time: %w", ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (windowsManager) Status(_ context.Context, role string) (Status, error) {
	out := Status{Role: role, System: true}
	handle, err := open(role, serviceQueryStatus|serviceQueryConfig)
	if errors.Is(err, errorServiceMissing) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	defer closeHandle(handle)
	out.Registered = true
	status, err := query(handle)
	if err != nil {
		return out, err
	}
	out.Running = status.state == stateRunning
	if out.Running {
		out.PID = int(status.pid)
	} else {
		out.ExitCode = status.code()
	}
	command, err := commandLine(handle)
	if err != nil {
		return out, err
	}
	if m := windowsCommand.FindStringSubmatch(command); m != nil {
		out.Executable, out.Home = m[1], SystemHome()
	}
	return out, nil
}

func commandLine(handle uintptr) (string, error) {
	type config struct {
		serviceType, startType, errorControl uint32
		binaryPath, loadOrderGroup           *uint16
		tagID                                uint32
		dependencies, account, displayName   *uint16
	}
	// 8 KiB is the documented maximum for this structure and its strings.
	buffer := make([]uint64, 1024)
	var needed uint32
	if _, err := call("read the service configuration", queryServiceConfig, handle, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)*8), uintptr(unsafe.Pointer(&needed))); err != nil {
		return "", err
	}
	start := unsafe.Pointer(&buffer[0])
	offset := uintptr(unsafe.Pointer((*config)(start).binaryPath)) - uintptr(start)
	return syscall.UTF16ToString(unsafe.Slice((*uint16)(start), len(buffer)*4)[offset/2:]), nil
}

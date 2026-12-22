package osservice

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	controlInterrogate = 4
	controlShutdown    = 5

	acceptStop     = 1
	acceptShutdown = 4

	errorNotImplemented = 120

	// A larger log is moved aside when the service starts.
	maxLogSize = 1 << 20
)

// dispatcher allows one attempt per process to reach the Service Control
// Manager, because Windows refuses a second one.
var dispatcher struct {
	sync.Mutex
	notAService bool
}

// Run runs a service until ctx ends or, below the Service Control Manager,
// until it asks for a stop. run gets a log writer only in the second case,
// because a service has no standard output.
func Run(ctx context.Context, role string, run func(ctx context.Context, log io.Writer) error) error {
	direct := func() error {
		return runDirect(ctx, func(ctx context.Context) error { return run(ctx, nil) })
	}
	dispatcher.Lock()
	if dispatcher.notAService {
		dispatcher.Unlock()
		return direct()
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	w := &windowsRun{ctx: ctx, cancel: cancel, role: role, run: run}
	name, err := syscall.UTF16PtrFromString(windowsName(role))
	if err != nil {
		dispatcher.Unlock()
		return err
	}
	table := [2]struct {
		name *uint16
		main uintptr
	}{{name, syscall.NewCallback(w.main)}}
	// This blocks for the lifetime of the service and fails at once when the
	// process was not started by the Service Control Manager.
	result, _, err := startServiceDispatcher.Call(uintptr(unsafe.Pointer(&table[0])))
	dispatcher.notAService = result == 0 && errors.Is(err, errorNotAService)
	alone := dispatcher.notAService
	dispatcher.Unlock()
	if result != 0 {
		return w.err
	}
	if alone {
		return direct()
	}
	return scmError("connect to the service manager", err)
}

type windowsRun struct {
	ctx    context.Context
	cancel context.CancelFunc
	role   string
	run    func(context.Context, io.Writer) error
	handle uintptr
	err    error
}

func (w *windowsRun) report(state, accepted, code, specific uint32) {
	status := serviceStatus{serviceType: serviceOwnProcess, state: state, accepted: accepted, exitCode: code, specificExitCode: specific}
	if state == stateStopPending {
		status.waitHint = 30_000
	}
	setServiceStatus.Call(w.handle, uintptr(unsafe.Pointer(&status)))
}

func (w *windowsRun) control(code, _, _, _ uintptr) uintptr {
	switch code {
	case controlStop, controlShutdown:
		w.report(stateStopPending, 0, 0, 0)
		w.cancel()
	case controlInterrogate:
	default:
		return errorNotImplemented
	}
	return 0
}

func (w *windowsRun) main(uintptr, uintptr) uintptr {
	name, _ := syscall.UTF16PtrFromString(windowsName(w.role))
	w.handle, _, w.err = registerServiceHandler.Call(uintptr(unsafe.Pointer(name)), syscall.NewCallback(w.control), 0)
	if w.handle == 0 {
		return 0
	}
	w.err = nil
	log := openLog(w.role)
	defer log.Close()
	w.report(stateRunning, acceptStop|acceptShutdown, 0, 0)
	w.err = runDirect(w.ctx, func(ctx context.Context) error { return w.run(ctx, log) })
	if w.err != nil {
		fmt.Fprintln(log, time.Now().UTC().Format(time.RFC3339), "error:", w.err)
	}
	switch {
	case w.err == nil:
		w.report(stateStopped, 0, 0, 0)
	case errors.Is(w.err, ErrRefused):
		w.report(stateStopped, 0, uint32(errorServiceSpecific), ExitRefused)
	case w.ctx.Err() != nil:
		w.report(stateStopped, 0, uint32(errorServiceSpecific), 1)
	default:
		// Ending without a report counts as a crash, and only a crash restarts.
		log.Close()
		os.Exit(1)
	}
	return 0
}

// openLog falls back to a writer that discards everything.
func openLog(role string) io.WriteCloser {
	path := filepath.Join(os.Getenv("NUNTIUS_HOME"), "logs", "nuntius-"+role+".log")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nopLog{}
	}
	if info, err := os.Stat(path); err == nil && info.Size() > maxLogSize {
		_ = os.Rename(path, path+".old")
	}
	log, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nopLog{}
	}
	return log
}

type nopLog struct{}

func (nopLog) Write(p []byte) (int, error) { return len(p), nil }
func (nopLog) Close() error                { return nil }

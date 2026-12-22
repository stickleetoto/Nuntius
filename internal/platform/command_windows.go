package platform

import (
	"fmt"
	"os/exec"
	"syscall"
	"unsafe"
)

var (
	kernel32                 = syscall.NewLazyDLL("kernel32.dll")
	createJobObject          = kernel32.NewProc("CreateJobObjectW")
	setInformationJobObject  = kernel32.NewProc("SetInformationJobObject")
	assignProcessToJobObject = kernel32.NewProc("AssignProcessToJobObject")
	terminateJobObject       = kernel32.NewProc("TerminateJobObject")
	ntResumeProcess          = syscall.NewLazyDLL("ntdll.dll").NewProc("NtResumeProcess")
)

const (
	createSuspended          = 0x4
	jobExtendedLimits        = 9
	jobKillOnClose           = 0x2000
	processTerminate         = 0x1
	processSetQuota          = 0x100
	processSuspendResume     = 0x800
	jobObjectAccessForAssign = processTerminate | processSetQuota | processSuspendResume
)

// startTree runs the command in a job object that dies with its last handle, so
// descendants also end when Nuntius itself crashes. The process starts
// suspended: otherwise it could start a child before it belongs to the job.
func startTree(cmd *exec.Cmd) (finish func(), err error) {
	handle, _, callErr := createJobObject.Call(0, 0)
	if handle == 0 {
		return nil, fmt.Errorf("create job object: %w", callErr)
	}
	job := syscall.Handle(handle)
	// JOBOBJECT_EXTENDED_LIMIT_INFORMATION: 144 bytes with 64-bit pointers and
	// 112 with 32-bit ones. LimitFlags is the DWORD at offset 16 in both.
	limits := [18]uint64{2: jobKillOnClose}
	size := 80 + 8*unsafe.Sizeof(handle)
	if ok, _, callErr := setInformationJobObject.Call(handle, jobExtendedLimits, uintptr(unsafe.Pointer(&limits)), size); ok == 0 {
		syscall.CloseHandle(job)
		return nil, fmt.Errorf("configure job object: %w", callErr)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createSuspended}
	cmd.Cancel = func() error {
		terminateJobObject.Call(handle, 1)
		// The process may not have joined the job yet.
		return cmd.Process.Kill()
	}
	if err := cmd.Start(); err != nil {
		syscall.CloseHandle(job)
		return nil, err
	}
	if err := joinAndResume(handle, cmd.Process.Pid); err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		syscall.CloseHandle(job)
		return nil, err
	}
	return func() { syscall.CloseHandle(job) }, nil
}

func joinAndResume(job uintptr, pid int) error {
	process, err := syscall.OpenProcess(jobObjectAccessForAssign, false, uint32(pid))
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(process)
	if ok, _, callErr := assignProcessToJobObject.Call(job, uintptr(process)); ok == 0 {
		return fmt.Errorf("assign process to job: %w", callErr)
	}
	if status, _, _ := ntResumeProcess.Call(uintptr(process)); int32(status) < 0 {
		return fmt.Errorf("resume process: status %#x", uint32(status))
	}
	return nil
}

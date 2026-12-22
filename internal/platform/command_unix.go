//go:build darwin || linux

package platform

import (
	"os/exec"
	"syscall"
)

// startTree gives the command its own process group, so one signal reaches all
// of its descendants.
func startTree(cmd *exec.Cmd) (finish func(), err error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	return func() {}, cmd.Start()
}

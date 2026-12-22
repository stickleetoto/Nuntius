// Package osservice registers the agent and the hub with the service manager
// of the operating system and runs them under its control.
package osservice

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
)

const (
	Agent = "agent"
	Hub   = "hub"

	// ExitRefused tells the service manager that a restart cannot help.
	ExitRefused = 78
)

var Roles = []string{Agent, Hub}

// ErrRefused marks a permanent refusal, such as a revoked device. The process
// ends with ExitRefused, and no service manager restarts it.
var ErrRefused = errors.New("refused permanently")

// Definition is everything a registration depends on.
type Definition struct {
	Role       string
	Executable string
	// Home becomes NUNTIUS_HOME of the service.
	Home string
	// System selects a service of the machine instead of the current user.
	System bool
}

func (d Definition) arguments() []string {
	if d.Role == Hub {
		return []string{"hub", "serve"}
	}
	return []string{"agent", "run"}
}

func (d Definition) description() string {
	if d.Role == Hub {
		return "Nuntius hub"
	}
	return "Nuntius device agent"
}

func (d Definition) check() error {
	if !slices.Contains(Roles, d.Role) {
		return fmt.Errorf("unknown service %q: use agent or hub", d.Role)
	}
	for _, path := range []string{d.Executable, d.Home} {
		if path == "" || strings.ContainsFunc(path, func(r rune) bool { return r < ' ' || r == 0x7f || r == '"' }) {
			return fmt.Errorf("a service cannot use the path %q", path)
		}
	}
	return nil
}

// Status describes a registration. Executable and Home are empty when the
// definition was not written by Nuntius.
type Status struct {
	Role       string `json:"role"`
	System     bool   `json:"system"`
	Registered bool   `json:"registered"`
	Running    bool   `json:"running"`
	PID        int    `json:"pid,omitempty"`
	// ExitCode belongs to the latest run and is only set while stopped.
	ExitCode   int    `json:"exit_code,omitempty"`
	Executable string `json:"executable,omitempty"`
	Home       string `json:"home,omitempty"`
}

// Manager controls registrations of one scope. Install never starts anything.
// Start also makes the service start again after a reboot, and Stop ends that.
type Manager interface {
	Install(ctx context.Context, d Definition) error
	Uninstall(ctx context.Context, role string) error
	Start(ctx context.Context, role string) error
	Stop(ctx context.Context, role string) error
	Status(ctx context.Context, role string) (Status, error)
}

type runner func(ctx context.Context, name string, args ...string) (string, error)

func runCommand(ctx context.Context, name string, args ...string) (string, error) {
	output, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	text := strings.TrimSpace(string(output))
	if err != nil {
		if text != "" {
			err = fmt.Errorf("%s: %w", text, err)
		}
		err = fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return text, err
}

func notRegistered(role string) error {
	return fmt.Errorf("the %s service is not registered: nuntius service install %s", role, role)
}

func alreadyRegistered(role string) error {
	return fmt.Errorf("the %s service is already registered: nuntius service uninstall %s", role, role)
}

// runDirect treats the end of ctx as a normal stop.
func runDirect(ctx context.Context, run func(context.Context) error) error {
	err := run(ctx)
	if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		return nil
	}
	return err
}

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"nuntius/internal/osservice"
)

const serviceUsage = `usage:
  nuntius service install <agent|hub> [--system]
  nuntius service uninstall <agent|hub> [--system]
  nuntius service start <agent|hub> [--system]
  nuntius service stop <agent|hub> [--system]
  nuntius service status [agent|hub] [--system]`

// newServices is replaced in tests, which must not touch real services.
var newServices = osservice.New

func (a *App) runService(ctx context.Context, args []string, jsonMode bool) error {
	o, err := parseOptions(args, nil, []string{"--system"})
	if err != nil {
		return err
	}
	if len(o.args) == 0 || len(o.args) > 2 || len(o.args) == 1 && o.args[0] != "status" {
		return errors.New(serviceUsage)
	}
	action, roles := o.args[0], osservice.Roles
	if len(o.args) == 2 {
		if !slices.Contains(roles, o.args[1]) {
			return fmt.Errorf("unknown service %q\n%s", o.args[1], serviceUsage)
		}
		roles = o.args[1:]
	}
	system := o.flags["--system"]
	manager, err := newServices(system)
	if err != nil {
		return err
	}
	role := roles[0]
	switch action {
	case "install":
		return a.serviceInstall(ctx, manager, role, system)
	case "uninstall":
		if err := manager.Uninstall(ctx, role); err != nil {
			return err
		}
		fmt.Fprintf(a.out, "Removed the %s service. Its data is unchanged.\n", role)
	case "start":
		if err := manager.Start(ctx, role); err != nil {
			return err
		}
		fmt.Fprintf(a.out, "Started the %s service. It also starts after a reboot until you stop it.\n", role)
	case "stop":
		if err := manager.Stop(ctx, role); err != nil {
			return err
		}
		fmt.Fprintf(a.out, "Stopped the %s service. It stays off after a reboot.\n", role)
	case "status":
		return a.serviceStatus(ctx, manager, roles, jsonMode)
	default:
		return errors.New(serviceUsage)
	}
	return nil
}

func (a *App) serviceInstall(ctx context.Context, manager osservice.Manager, role string, system bool) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	home, err := filepath.Abs(a.root)
	if err != nil {
		return err
	}
	if system || runtime.GOOS == "windows" {
		home = osservice.SystemHome()
	}
	d := osservice.Definition{Role: role, Executable: stablePath(executable), Home: home, System: system}
	if err := manager.Install(ctx, d); err != nil {
		return err
	}
	fmt.Fprintf(a.out, "Registered the %s service. It is not running yet.\nProgram %s\nState   %s\n", role, d.Executable, d.Home)
	command := "nuntius service start " + role
	if system {
		command += " --system"
	}
	if home != a.root {
		fmt.Fprintf(a.out, "Set it up with NUNTIUS_HOME pointing to this state directory first.\n")
	}
	fmt.Fprintf(a.out, "Start it with: %s\n", command)
	if runtime.GOOS == "linux" && !system {
		fmt.Fprintln(a.out, "It stops when you log out, unless you run: loginctl enable-linger")
	}
	return nil
}

// stablePath leads through the Homebrew link, because the real folder has the
// version in its name and disappears with the next upgrade.
func stablePath(executable string) string {
	if prefix, _, ok := strings.Cut(executable, "/Cellar/nuntius/"); ok {
		return prefix + "/opt/nuntius/bin/nuntius"
	}
	return executable
}

func (a *App) serviceStatus(ctx context.Context, manager osservice.Manager, roles []string, jsonMode bool) error {
	statuses := make([]osservice.Status, 0, len(roles))
	for _, role := range roles {
		status, err := manager.Status(ctx, role)
		if err != nil {
			return err
		}
		statuses = append(statuses, status)
	}
	if jsonMode {
		return a.printValue(statuses, true)
	}
	for _, s := range statuses {
		switch {
		case !s.Registered:
			fmt.Fprintf(a.out, "%-6s not registered\n", s.Role)
		case s.Running:
			fmt.Fprintf(a.out, "%-6s running, process %d\n", s.Role, s.PID)
			if s.Executable == "" {
				fmt.Fprintln(a.out, "       its registration was edited, so an update restarts it but does not save its settings")
			}
		case s.ExitCode == osservice.ExitRefused:
			fmt.Fprintf(a.out, "%-6s stopped, refused permanently and not restarted\n", s.Role)
		default:
			fmt.Fprintf(a.out, "%-6s stopped, last exit code %d\n", s.Role, s.ExitCode)
		}
	}
	return nil
}

// runRole runs the agent or the hub until ctx ends or the service manager
// stops it. run returns an error wrapping osservice.ErrRefused when a restart
// cannot help. Below launchd and the Windows service manager the output goes to a
// log file.
func (a *App) runRole(ctx context.Context, role string, run func(context.Context) error) error {
	return osservice.Run(ctx, role, func(ctx context.Context, log io.Writer) error {
		if log != nil {
			a.out, a.err = terminalWriter{log}, terminalWriter{log}
		}
		return run(ctx)
	})
}

// exitCode is the process result for an error that Run returned.
func exitCode(err error) int {
	if errors.Is(err, osservice.ErrRefused) {
		return osservice.ExitRefused
	}
	return 1
}

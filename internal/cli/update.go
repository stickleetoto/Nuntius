package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"nuntius/internal/release"
	"nuntius/internal/update"
	"nuntius/pkg/version"
)

const updateUsage = `usage:
  nuntius update check <archive|directory> [options]
  nuntius update apply <archive|directory> [options] [--health-wait 10s]
  nuntius update rollback [--restore-settings] [--health-wait 10s]
options:
  --allow-unsigned          accept a release without a signature
  --allow-downgrade         accept a version that is not newer
  --allowed-signers FILE    trust the release keys in this OpenSSH file`

// defaultHealthWait covers a service that fails shortly after its start.
const defaultHealthWait = 10 * time.Second

func (a *App) runUpdate(ctx context.Context, args []string, jsonMode bool) error {
	if len(args) == 0 {
		return errors.New(updateUsage)
	}
	if args[0] != "check" {
		surviveHangup()
	}
	switch args[0] {
	case "check", "apply":
		return a.updateFrom(ctx, args[0] == "apply", args[1:], jsonMode)
	case "rollback":
		return a.updateRollback(ctx, args[1:])
	}
	return fmt.Errorf("unknown update command %q\n%s", args[0], updateUsage)
}

// surviveHangup lets a started change finish when the terminal closes, for
// example with a lost SSH session. Without it, the first message to a closed
// pipe would end this process too.
func surviveHangup() { signal.Ignore(syscall.SIGHUP, syscall.SIGPIPE) }

func (a *App) updater(healthWait time.Duration) (update.Updater, error) {
	executable, err := os.Executable()
	if err != nil {
		return update.Updater{}, err
	}
	if executable, err = filepath.EvalSymlinks(executable); err != nil {
		return update.Updater{}, err
	}
	home, err := filepath.Abs(a.root)
	if err != nil {
		return update.Updater{}, err
	}
	u := update.Updater{
		Version: version.Version, OS: runtime.GOOS, Arch: runtime.GOARCH,
		Executable: executable, Home: home, HealthWait: healthWait, FreeSpace: update.FreeSpace,
		Log: func(message string) { fmt.Fprintln(a.err, message) },
	}
	scopes := []bool{false}
	if runtime.GOOS == "linux" {
		scopes = append(scopes, true)
	}
	for _, system := range scopes {
		manager, err := newServices(system)
		if err != nil {
			// The program can still be updated, for example with sudo on macOS.
			fmt.Fprintln(a.err, "warning: services are not checked:", err)
			continue
		}
		u.Managers = append(u.Managers, manager)
	}
	return u, nil
}

func (a *App) updateFrom(ctx context.Context, apply bool, args []string, jsonMode bool) error {
	valued := []string{"--allowed-signers"}
	if apply {
		valued = append(valued, "--health-wait")
	}
	o, err := parseOptions(args, valued, []string{"--allow-unsigned", "--allow-downgrade"})
	if err != nil {
		return err
	}
	if len(o.args) != 1 {
		return errors.New(updateUsage)
	}
	wait, err := o.duration("--health-wait", defaultHealthWait, time.Second, 5*time.Minute)
	if err != nil {
		return err
	}
	u, err := a.updater(wait)
	if err != nil {
		return err
	}
	opts := update.Options{AllowUnsigned: o.flags["--allow-unsigned"], AllowDowngrade: o.flags["--allow-downgrade"], AllowedSigners: o.values["--allowed-signers"]}
	if apply {
		report, err := u.Apply(ctx, o.args[0], opts)
		if err != nil {
			return err
		}
		if jsonMode {
			return a.printValue(report, true)
		}
		for _, note := range report.Notes {
			fmt.Fprintln(a.err, "note:", note)
		}
		fmt.Fprintf(a.out, "Updated from %s to %s (%s). Undo it with: nuntius update rollback\n", report.From, report.To, report.Signature)
		return nil
	}
	report, err := u.Check(ctx, o.args[0], opts)
	if err != nil {
		return err
	}
	if jsonMode {
		if err := a.printValue(report, true); err != nil {
			return err
		}
	} else {
		a.printUpdateReport(report)
	}
	if n := len(report.Problems); n > 0 {
		return fmt.Errorf("this release cannot be installed as it is: %d problem(s)", n)
	}
	return nil
}

func (a *App) printUpdateReport(r update.Report) {
	fmt.Fprintf(a.out, "Installed  %s\nRelease    %s, commit %s\n", r.From, r.To, r.Commit)
	if r.Signature == release.Signed {
		fmt.Fprintf(a.out, "Signature  valid, key %s\n", r.Key)
	} else {
		fmt.Fprintln(a.out, "Signature  none, the release is unsigned. Only its checksums were checked.")
	}
	if r.SpaceNeeded > 0 {
		fmt.Fprintf(a.out, "Disk       %d MiB needed, %d MiB free\n", r.SpaceNeeded>>20, r.SpaceFree>>20)
	}
	for _, service := range r.Services {
		if service.Running {
			fmt.Fprintf(a.out, "Service    %s will restart\n", service)
		} else {
			fmt.Fprintf(a.out, "Service    %s is stopped and stays stopped\n", service)
		}
	}
	for _, note := range r.Notes {
		fmt.Fprintf(a.out, "Note       %s\n", note)
	}
	for _, problem := range r.Problems {
		fmt.Fprintf(a.out, "Problem    %s\n", problem)
	}
	if len(r.Problems) == 0 {
		fmt.Fprintln(a.out, "Result     ready to install")
	}
}

func (a *App) updateRollback(ctx context.Context, args []string) error {
	o, err := parseOptions(args, []string{"--health-wait"}, []string{"--restore-settings"})
	if err != nil {
		return err
	}
	if len(o.args) != 0 {
		return errors.New(updateUsage)
	}
	wait, err := o.duration("--health-wait", defaultHealthWait, time.Second, 5*time.Minute)
	if err != nil {
		return err
	}
	u, err := a.updater(wait)
	if err != nil {
		return err
	}
	from, to, err := u.Rollback(ctx, o.flags["--restore-settings"])
	if err != nil {
		return err
	}
	fmt.Fprintf(a.out, "Returned from %s to %s\n", from, to)
	return nil
}

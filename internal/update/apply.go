package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"nuntius/internal/osservice"
	"nuntius/internal/storage/filelock"
)

const (
	serviceTimeout = 45 * time.Second
	pollInterval   = 200 * time.Millisecond
)

// ProblemsError stops an update before anything changed.
type ProblemsError []string

func (e ProblemsError) Error() string {
	return "the update was not started:\n  - " + strings.Join(e, "\n  - ")
}

func (u Updater) lock(ctx context.Context) (func(), error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return filelock.Acquire(ctx, filepath.Join(u.Home, "update", "update.lock"))
}

// Apply checks the release, replaces the program and restarts the services
// that were running. It returns to the previous version when one of them does
// not keep running.
func (u Updater) Apply(ctx context.Context, source string, opts Options) (Report, error) {
	release, err := u.lock(ctx)
	if err != nil {
		return Report{}, err
	}
	defer release()
	p, err := u.check(ctx, source, opts)
	if err != nil {
		return p.Report, err
	}
	if len(p.Problems) > 0 {
		return p.Report, ProblemsError(p.Problems)
	}
	staged, err := u.stage(p.program)
	if err != nil {
		return p.Report, fmt.Errorf("prepare the new program: %w", err)
	}
	defer os.Remove(staged)
	if err := runsAs(ctx, staged, p.To); err != nil {
		return p.Report, fmt.Errorf("nothing was changed: %w", err)
	}

	// From here on an interruption must not leave a half-finished state.
	ctx = context.WithoutCancel(ctx)
	var running []Service
	for _, service := range p.Services {
		if service.Running {
			running = append(running, service)
		}
	}
	resume := func(cause error, stopped []Service) error {
		for _, service := range stopped {
			cause = errors.Join(cause, u.start(ctx, service))
		}
		return cause
	}
	for i, service := range running {
		u.log("Stopping %s", service)
		if err := u.stop(ctx, service); err != nil {
			return p.Report, resume(fmt.Errorf("nothing was changed: %w", err), running[:i+1])
		}
	}
	saved, err := u.saveBackup(p, running)
	if err != nil {
		return p.Report, resume(fmt.Errorf("nothing was changed, because the backup failed: %w", err), running)
	}
	if err := replace(u.Executable, staged); err != nil {
		return p.Report, resume(fmt.Errorf("the program was not replaced: %w", err), running)
	}
	u.log("Installed version %s", p.To)
	for _, service := range running {
		if err := u.start(ctx, service); err != nil {
			u.log("%s failed with version %s, returning to %s", service, p.To, p.From)
			failure := fmt.Errorf("version %s did not keep running: %w", p.To, err)
			if err := u.restore(ctx, saved, running, false); err != nil {
				return p.Report, errors.Join(failure, fmt.Errorf("returning to version %s failed too: %w", p.From, err))
			}
			return p.Report, fmt.Errorf("%w; version %s is back in place and running", failure, p.From)
		}
	}
	return p.Report, nil
}

// Rollback returns to the version before the latest update. restoreAll also
// brings back every setting from that time instead of only unreadable ones.
func (u Updater) Rollback(ctx context.Context, restoreAll bool) (from, to string, err error) {
	release, err := u.lock(ctx)
	if err != nil {
		return "", "", err
	}
	defer release()
	saved, err := u.loadBackup()
	if err != nil {
		return "", "", err
	}
	if _, err := saved.program(); err != nil {
		return "", "", err
	}
	// The saved program itself can run this when the installed one is broken.
	u.Executable = saved.Executable
	registered, err := u.services(ctx)
	if err != nil {
		return "", "", err
	}
	var services []Service
	for _, service := range registered {
		if service.Running || saved.ran(service) {
			services = append(services, service)
		}
	}
	return saved.To, saved.From, u.restore(context.WithoutCancel(ctx), saved, services, restoreAll)
}

func (b backup) ran(s Service) bool {
	for _, service := range b.Services {
		if service.Role == s.Role && service.System == s.System {
			return true
		}
	}
	return false
}

// restore continues after a failed stop, because a broken version must not
// stay only for that reason.
func (u Updater) restore(ctx context.Context, saved backup, services []Service, all bool) error {
	program, err := saved.program()
	if err != nil {
		return err
	}
	staged, err := u.stage(program)
	if err != nil {
		return err
	}
	defer os.Remove(staged)
	var problems []error
	for _, service := range services {
		problems = append(problems, u.stop(ctx, service))
	}
	files, err := saved.restoreState(all)
	problems = append(problems, err)
	for _, name := range files {
		u.log("Restored %s", name)
	}
	if err := replace(u.Executable, staged); err != nil {
		return errors.Join(append(problems, err)...)
	}
	for _, service := range services {
		problems = append(problems, u.start(ctx, service))
	}
	if err := errors.Join(problems...); err != nil {
		return err
	}
	return saved.close()
}

// stage writes the program next to the installed one, so that the final step
// is a rename on the same disk.
func (u Updater) stage(program []byte) (string, error) {
	installed, err := os.Stat(u.Executable)
	mode := os.FileMode(0o755)
	if err == nil {
		mode = installed.Mode().Perm() | 0o500
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	file, err := os.CreateTemp(filepath.Dir(u.Executable), ".nuntius-update-*"+filepath.Ext(u.Executable))
	if err != nil {
		return "", err
	}
	_, err = file.Write(program)
	if err == nil {
		err = file.Chmod(mode)
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(file.Name())
	}
	return file.Name(), err
}

// runsAs starts the program once, which finds a build that this system cannot run.
func runsAs(ctx context.Context, program, version string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, program, "version", "--json").Output()
	if err != nil {
		return fmt.Errorf("the new program does not run here: %w", err)
	}
	var info struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(output, &info); err != nil || info.Version != version {
		return fmt.Errorf("the new program does not report version %s", version)
	}
	return nil
}

func (u Updater) log(format string, args ...any) {
	if u.Log != nil {
		u.Log(fmt.Sprintf(format, args...))
	}
}

func (u Updater) stop(ctx context.Context, service Service) error {
	ctx, cancel := context.WithTimeout(ctx, serviceTimeout)
	defer cancel()
	if err := service.manager.Stop(ctx, service.Role); err != nil {
		return fmt.Errorf("stop %s: %w", service, err)
	}
	return nil
}

// start returns once the service kept one process for the whole health wait.
func (u Updater) start(ctx context.Context, service Service) error {
	u.log("Starting %s", service)
	ctx, cancel := context.WithTimeout(ctx, serviceTimeout+2*u.HealthWait)
	defer cancel()
	if err := service.manager.Start(ctx, service.Role); err != nil {
		return fmt.Errorf("start %s: %w", service, err)
	}
	begin := time.Now()
	var first osservice.Status
	var since time.Time
	for {
		status, err := service.manager.Status(ctx, service.Role)
		switch {
		case err != nil:
			return fmt.Errorf("status of %s: %w", service, err)
		case first.Running && (!status.Running || status.PID != first.PID), !status.Running && status.ExitCode != 0:
			return fmt.Errorf("%s stopped after its start with exit code %d", service, status.ExitCode)
		case status.Running && !first.Running:
			first, since = status, time.Now()
		case status.Running && time.Since(since) >= u.HealthWait:
			return nil
		case !status.Running && time.Since(begin) >= u.HealthWait:
			return fmt.Errorf("%s did not start", service)
		}
		time.Sleep(pollInterval)
	}
}

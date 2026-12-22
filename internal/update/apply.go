package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"nuntius/internal/osservice"
	"nuntius/internal/release"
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
	unlock, err := u.lockProgram(ctx)
	if err != nil {
		return p.Report, err
	}
	defer unlock()
	if now, err := sumFile(u.Executable); err != nil || now != p.installed {
		return p.Report, errors.Join(errors.New("nothing was changed, because another update replaced the program meanwhile"), err)
	}
	staged, err := u.stage(p.program)
	if err != nil {
		return p.Report, fmt.Errorf("prepare the new program: %w", err)
	}
	defer os.Remove(staged)
	if err := runsAs(ctx, staged, p.To); err != nil {
		return p.Report, fmt.Errorf("nothing was changed: %w", err)
	}
	return p.Report, u.install(context.WithoutCancel(ctx), p, staged)
}

// install must not stop half way, so it runs without a deadline.
func (u Updater) install(ctx context.Context, p plan, staged string) error {
	var running []Service
	for _, service := range p.Services {
		if service.Running {
			running = append(running, service)
		}
	}
	err := u.writeJournal(journal{From: p.From, To: p.To, SHA256: p.installed, Installed: release.Sum(p.program), Services: recorded(running)})
	if err != nil {
		return fmt.Errorf("nothing was changed: %w", err)
	}
	resume := func(cause error, stopped []Service) error {
		return errors.Join(cause, u.finish(ctx, stopped))
	}
	for i, service := range running {
		u.log("Stopping %s", service)
		if err := u.stop(ctx, service); err != nil {
			return resume(fmt.Errorf("nothing was changed: %w", err), running[:i+1])
		}
	}
	saved, err := u.saveBackup(p, running)
	if err != nil {
		return resume(fmt.Errorf("nothing was changed, because the backup failed: %w", err), running)
	}
	if err := replace(u.Executable, staged); err != nil {
		return resume(fmt.Errorf("the program was not replaced: %w", err), running)
	}
	u.log("Installed version %s", p.To)
	for _, service := range running {
		if err := u.start(ctx, service); err != nil {
			u.log("%s failed with version %s, returning to %s", service, p.To, p.From)
			failure := fmt.Errorf("version %s did not keep running: %w", p.To, err)
			if err := u.restore(ctx, saved, p.homes, running, false); err != nil {
				return errors.Join(failure, fmt.Errorf("returning to version %s failed too: %w", p.From, err))
			}
			return fmt.Errorf("%w; version %s is back in place and running", failure, p.From)
		}
	}
	return u.closeJournal()
}

// Rollback returns to the version before the latest update and also finishes
// what an interruption left. restoreAll brings back every setting from that
// time instead of only missing, damaged and unreadable ones.
func (u Updater) Rollback(ctx context.Context, restoreAll bool) (from, to string, err error) {
	release, err := u.lock(ctx)
	if err != nil {
		return "", "", err
	}
	defer release()
	saved, noBackup := u.loadBackup()
	if noBackup != nil && !errors.Is(noBackup, ErrNoBackup) {
		return "", "", noBackup
	}
	if noBackup == nil {
		// The saved program itself can run this when the installed one is broken.
		if sameFile(u.Executable, filepath.Join(saved.dir, saved.Program)) {
			u.Executable = saved.Executable
		}
		if !sameFile(u.Executable, saved.Executable) {
			return "", "", fmt.Errorf("the backup in %s belongs to %s, not to this program", saved.dir, saved.Executable)
		}
	}
	open, err := u.openJournal()
	if err != nil {
		return "", "", err
	}
	if open == nil && noBackup != nil {
		return "", "", noBackup
	}
	unlock, err := u.lockProgram(ctx)
	if err != nil {
		return "", "", err
	}
	defer unlock()
	if open, err = u.openJournal(); err != nil {
		return "", "", err
	}
	if open != nil && open.Home != u.Home {
		return "", "", u.otherHome(*open)
	}
	installed, err := sumFile(u.Executable)
	if err != nil {
		return "", "", err
	}
	registered, err := u.services(ctx)
	if err != nil {
		return "", "", err
	}
	var services []Service
	for _, service := range registered {
		if service.Running || service.in(saved.Services) || open != nil && service.in(open.Services) {
			services = append(services, service)
		}
	}
	ctx = context.WithoutCancel(ctx)
	// The previous program is in place. Only the end is missing.
	if open != nil && installed == open.SHA256 && (!open.Rollback || noBackup != nil) {
		return open.To, open.From, u.finish(ctx, services)
	}
	switch {
	case noBackup != nil:
		return "", "", noBackup
	case installed == saved.SHA256 && open == nil:
		return "", "", fmt.Errorf("version %s is already installed", saved.From)
	case installed != "" && installed != saved.SHA256 && installed != saved.Installed:
		return "", "", fmt.Errorf("%s is not version %s that update installed, so it stays: replace it by hand if you want version %s back", u.Executable, saved.To, saved.From)
	}
	return saved.To, saved.From, u.restore(ctx, saved, u.homes(registered), services, restoreAll)
}

// restore continues after a failed stop, because a broken version must not
// stay only for that reason.
func (u Updater) restore(ctx context.Context, saved backup, homes []string, services []Service, all bool) error {
	program, err := saved.program()
	if err != nil {
		return err
	}
	settings := map[string]map[string][]byte{}
	for _, home := range homes {
		if settings[home], err = saved.settings(home); err != nil {
			return err
		}
	}
	for _, home := range saved.Homes {
		if !slices.Contains(homes, home.Path) {
			u.log("No registered service uses %s, so its settings stay as they are", home.Path)
		}
	}
	staged, err := u.stage(program)
	if err != nil {
		return err
	}
	defer os.Remove(staged)
	err = u.writeJournal(journal{Rollback: true, From: saved.From, To: saved.To, SHA256: saved.SHA256, Installed: saved.Installed, Services: recorded(services)})
	if err != nil {
		return err
	}
	var problems []error
	for _, service := range services {
		problems = append(problems, u.stop(ctx, service))
	}
	incomplete := false
	for _, home := range homes {
		if err := u.restoreState(home, settings[home], saved.StateSchemas, all); err != nil {
			problems, incomplete = append(problems, err), true
		}
	}
	if err := replace(u.Executable, staged); err != nil {
		problems, incomplete = append(problems, err), true
	}
	if err := u.startAll(ctx, services); err != nil {
		problems, incomplete = append(problems, err), true
	}
	if incomplete {
		problems = append(problems, errUnfinished)
	} else {
		problems = append(problems, saved.close(), u.closeJournal())
	}
	return errors.Join(problems...)
}

var errUnfinished = errors.New("this is not finished: solve the problem and repeat nuntius update rollback")

// finish starts the services when nothing else is left to do. The journal stays
// until they run, so that the work can be repeated and check reports it.
func (u Updater) finish(ctx context.Context, services []Service) error {
	if err := u.startAll(ctx, services); err != nil {
		return errors.Join(err, errUnfinished)
	}
	return u.closeJournal()
}

func (u Updater) startAll(ctx context.Context, services []Service) error {
	var problems []error
	for _, service := range services {
		problems = append(problems, u.start(ctx, service))
	}
	return errors.Join(problems...)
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

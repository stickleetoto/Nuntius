package osservice

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// recorder answers commands by prefix and records what was run.
type recorder struct {
	calls   []string
	answers map[string]string
	fail    map[string]bool
}

func (r *recorder) run(_ context.Context, name string, args ...string) (string, error) {
	line := strings.Join(append([]string{name}, args...), " ")
	r.calls = append(r.calls, line)
	for prefix := range r.fail {
		if strings.HasPrefix(line, prefix) {
			return "", errors.New("failed")
		}
	}
	for prefix, answer := range r.answers {
		if strings.HasPrefix(line, prefix) {
			return answer, nil
		}
	}
	return "", nil
}

func (r *recorder) has(prefix string) bool {
	return slices.ContainsFunc(r.calls, func(line string) bool { return strings.HasPrefix(line, prefix) })
}

func TestSystemdLifecycle(t *testing.T) {
	ctx := context.Background()
	r := &recorder{}
	s := &systemd{dir: filepath.Join(t.TempDir(), "user"), run: r.run}
	if err := s.Uninstall(ctx, Agent); err == nil {
		t.Fatal("removed a service that does not exist")
	}
	if err := s.Install(ctx, userAgent); err != nil {
		t.Fatal(err)
	}
	if want := []string{"systemctl --user daemon-reload"}; !slices.Equal(r.calls, want) {
		t.Fatalf("install ran %q, want only %q", r.calls, want)
	}
	if err := s.Install(ctx, userAgent); err == nil || !strings.Contains(err.Error(), "already registered") {
		t.Fatalf("registered twice: %v", err)
	}
	r.answers = map[string]string{"systemctl --user show": "LoadState=loaded\nActiveState=failed\nMainPID=0\nExecMainStatus=78\nFragmentPath=" + s.path(Agent)}
	status, err := s.Status(ctx, Agent)
	if err != nil {
		t.Fatal(err)
	}
	if want := (Status{Role: Agent, Registered: true, ExitCode: 78, Executable: userAgent.Executable, Home: userAgent.Home}); status != want {
		t.Fatalf("got %+v, want %+v", status, want)
	}
	if err := s.Start(ctx, Agent); err != nil || !r.has("systemctl --user enable --now nuntius-agent.service") {
		t.Fatalf("start: %v, %q", err, r.calls)
	}
	if err := s.Uninstall(ctx, Agent); err != nil || !r.has("systemctl --user disable --now nuntius-agent.service") {
		t.Fatalf("uninstall: %v, %q", err, r.calls)
	}
	if _, err := os.Stat(s.path(Agent)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the unit file is still there")
	}
}

func TestFailedRegistrationLeavesNoUnit(t *testing.T) {
	r := &recorder{fail: map[string]bool{"systemctl": true}}
	s := &systemd{dir: t.TempDir(), run: r.run}
	if err := s.Install(context.Background(), userAgent); err == nil {
		t.Fatal("systemd did not answer, but the service counts as registered")
	}
	if entries, _ := os.ReadDir(s.dir); len(entries) != 0 {
		t.Fatalf("left %v", entries)
	}
}

func TestSystemdSystemServiceNeedsAccount(t *testing.T) {
	r := &recorder{}
	s := &systemd{system: true, dir: t.TempDir(), run: r.run, check: func(string) error { return nil }, lookup: func(string) error { return errors.New("no such user") }}
	if err := s.Install(context.Background(), systemHub); err == nil || !strings.Contains(err.Error(), "useradd") {
		t.Fatalf("got %v", err)
	}
	if entries, _ := os.ReadDir(s.dir); len(entries) != 0 || len(r.calls) != 0 {
		t.Fatal("a failed install changed something")
	}
	s.lookup = func(string) error { return nil }
	if err := s.Install(context.Background(), systemHub); err != nil || !slices.Equal(r.calls, []string{"systemctl daemon-reload"}) {
		t.Fatalf("%v, %q", err, r.calls)
	}
}

func TestReplaceableProgramIsNotRegistered(t *testing.T) {
	refuse := errors.New("others can change it")
	s := &systemd{system: true, dir: t.TempDir(), run: (&recorder{}).run, check: func(string) error { return refuse }, lookup: func(string) error { return nil }}
	if err := s.Install(context.Background(), systemHub); !errors.Is(err, refuse) {
		t.Fatalf("got %v", err)
	}
	if entries, _ := os.ReadDir(s.dir); len(entries) != 0 {
		t.Fatalf("left %v", entries)
	}
}

// The unit of a package is registered, but only the package can remove it.
func TestPackagedUnit(t *testing.T) {
	ctx, r := context.Background(), &recorder{}
	s := &systemd{system: true, dir: t.TempDir(), packaged: []string{t.TempDir()}, run: r.run, check: func(string) error { return nil }, lookup: func(string) error { return nil }}
	unit := filepath.Join(s.packaged[0], unitName(Hub))
	text, err := SystemdUnit(systemHub)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unit, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	r.answers = map[string]string{"systemctl show": "LoadState=loaded\nActiveState=inactive\nFragmentPath=" + unit}
	if status, err := s.Status(ctx, Hub); err != nil || !status.Registered {
		t.Fatalf("%+v, %v", status, err)
	}
	if err := s.Uninstall(ctx, Hub); err == nil || !strings.Contains(err.Error(), "belongs to the installed package") {
		t.Fatalf("uninstall: %v", err)
	}
	if err := s.Install(ctx, systemHub); err == nil || !strings.Contains(err.Error(), "package already registers") {
		t.Fatalf("install: %v", err)
	}
	if err := s.Uninstall(ctx, Agent); err == nil || !strings.Contains(err.Error(), "not registered") {
		t.Fatalf("other role: %v", err)
	}
	if _, err := os.Stat(unit); err != nil || r.has("systemctl disable") {
		t.Fatalf("changed the packaged unit: %v, %q", err, r.calls)
	}
}

func TestLaunchdLifecycle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a LaunchAgent needs POSIX paths")
	}
	ctx := context.Background()
	target := "gui/501/io.github.stickleetoto.nuntius.agent"
	r := &recorder{fail: map[string]bool{"launchctl print": true}}
	l := &launchd{dir: filepath.Join(t.TempDir(), "LaunchAgents"), uid: 501, run: r.run}
	d := macAgent
	if err := l.Start(ctx, Agent); err == nil {
		t.Fatal("started a service that does not exist")
	}
	// A relative home fails before anything is written.
	d.Home = "x"
	if err := l.Install(ctx, d); err == nil || len(r.calls) != 0 {
		t.Fatalf("%v, %q", err, r.calls)
	}
	d.Home = t.TempDir()
	if err := l.Install(ctx, d); err != nil {
		t.Fatal(err)
	}
	if want := []string{"launchctl disable " + target}; !slices.Equal(r.calls, want) {
		t.Fatalf("install ran %q, want only %q", r.calls, want)
	}
	status, err := l.Status(ctx, Agent)
	if err != nil || status != (Status{Role: Agent, Registered: true, Executable: d.Executable, Home: d.Home}) {
		t.Fatalf("%+v, %v", status, err)
	}
	r.calls = nil
	if err := l.Start(ctx, Agent); err != nil || !slices.Equal(r.calls, []string{"launchctl enable " + target, "launchctl print " + target, "launchctl bootstrap gui/501 " + l.path(Agent)}) {
		t.Fatalf("%v, %q", err, r.calls)
	}
	r.fail, r.answers = nil, map[string]string{"launchctl print": "x = {\n\tstate = running\n\tpid = 4242\n}"}
	if status, err := l.Status(ctx, Agent); err != nil || !status.Running || status.PID != 4242 {
		t.Fatalf("%+v, %v", status, err)
	}
	r.answers["launchctl print"] = "x = {\n\tstate = not running\n\tlast exit code = 1\n}"
	if status, err := l.Status(ctx, Agent); err != nil || status.Running || status.ExitCode != 1 {
		t.Fatalf("%+v, %v", status, err)
	}
	r.answers, r.fail = nil, map[string]bool{"launchctl print": true}
	if err := l.Uninstall(ctx, Agent); err != nil {
		t.Fatal(err)
	}
	if status, err := l.Status(ctx, Agent); err != nil || status.Registered {
		t.Fatalf("%+v, %v", status, err)
	}
}

func TestRunDirect(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	if err := runDirect(ctx, func(context.Context) error { return ErrRefused }); !errors.Is(err, ErrRefused) {
		t.Fatalf("lost the refusal: %v", err)
	}
	cancel()
	if err := runDirect(ctx, func(ctx context.Context) error { return fmt.Errorf("stopped: %w", ctx.Err()) }); err != nil {
		t.Fatalf("a requested stop is not a failure: %v", err)
	}
}

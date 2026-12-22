package osservice

import (
	"context"
	"errors"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// cycleVariable selects the scope of TestRealServiceCycle: user or system. It
// registers a real service, so only disposable CI machines set it.
const cycleVariable = "NUNTIUS_SERVICE_TEST"

// The service manager starts this test binary with the arguments of the real
// program. It then acts as the service.
func TestMain(m *testing.M) {
	if slices.Equal(os.Args[1:], Definition{Role: Agent}.arguments()) {
		os.Exit(serve())
	}
	os.Exit(m.Run())
}

func serve() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	home := filepath.Join(os.Getenv("NUNTIUS_HOME"), "agent")
	if err := os.MkdirAll(home, 0o700); err != nil {
		return 9
	}
	note := func(line string) {
		file, err := os.OpenFile(filepath.Join(home, "events"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			os.Exit(9)
		}
		defer file.Close()
		file.WriteString(line + "\n")
	}
	err := Run(ctx, Agent, func(ctx context.Context, _ io.Writer) error {
		note("started")
		mode, _ := os.ReadFile(filepath.Join(home, "mode"))
		switch string(mode) {
		case "refuse":
			return ErrRefused
		case "crash":
			return errors.New("crashed")
		}
		<-ctx.Done()
		note("stopped")
		return ctx.Err()
	})
	switch {
	case errors.Is(err, ErrRefused):
		return ExitRefused
	case err != nil:
		return 1
	}
	return 0
}

// Without a service manager Run must call the function directly.
func TestRunOutsideServiceManager(t *testing.T) {
	want := errors.New("result")
	err := Run(context.Background(), Agent, func(_ context.Context, log io.Writer) error {
		if log != nil {
			t.Error("got a service log")
		}
		return want
	})
	if !errors.Is(err, want) {
		t.Fatalf("got %v", err)
	}
}

func TestLaunchdRefusalEndsSuccessfully(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("launchd only")
	}
	refuse := func(context.Context, io.Writer) error { return ErrRefused }
	if err := Run(context.Background(), Agent, refuse); !errors.Is(err, ErrRefused) {
		t.Fatalf("lost the refusal: %v", err)
	}
	t.Setenv(supervisorVariable, launchdSupervisor)
	if err := Run(context.Background(), Agent, refuse); err != nil {
		t.Fatalf("launchd would restart after %v", err)
	}
}

func TestRealServiceCycle(t *testing.T) {
	scope := os.Getenv(cycleVariable)
	if scope == "" {
		t.Skipf("registers a real service; set %s=user or system on a disposable machine", cycleVariable)
	}
	system := scope == "system"
	home, bin := t.TempDir(), t.TempDir()
	if system {
		home, bin = SystemHome(), "/usr/local/lib/nuntius-test"
		if runtime.GOOS == "windows" {
			bin = `C:\Program Files\NuntiusTest`
		}
		if err := os.MkdirAll(bin, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(bin); os.RemoveAll(home) })
	}
	// macOS temporary folders are links, and launchd reports the real path.
	bin, err := filepath.EvalSymlinks(bin)
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(bin, "nuntius-service-test")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	data, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, data, 0o755); err != nil {
		t.Fatal(err)
	}
	manager, err := New(system)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	status := func() Status {
		t.Helper()
		s, err := manager.Status(ctx, Agent)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	events := func(name string) int {
		data, _ := os.ReadFile(filepath.Join(home, "agent", "events"))
		return strings.Count(string(data), name+"\n")
	}
	setMode := func(mode string) {
		t.Helper()
		os.Remove(filepath.Join(home, "agent", "events"))
		if err := os.WriteFile(filepath.Join(home, "agent", "mode"), []byte(mode), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	waitFor := func(what string, limit time.Duration, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(limit); !ok(); time.Sleep(200 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("no %s after %s; status %+v, %d starts", what, limit, status(), events("started"))
			}
		}
		t.Logf("%s: %+v", what, status())
	}

	if status().Registered {
		t.Fatal("a service with this name already exists")
	}
	if err := manager.Install(ctx, Definition{Role: Agent, Executable: exe, Home: home, System: system}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := manager.Status(context.Background(), Agent); err == nil && s.Registered {
			manager.Uninstall(context.Background(), Agent)
		}
	})
	time.Sleep(3 * time.Second)
	if s := status(); !s.Registered || s.Running || events("started") != 0 || s.Executable != exe || s.Home != home {
		t.Fatalf("installing must only register: %+v, %d starts", s, events("started"))
	}

	if err := manager.Start(ctx, Agent); err != nil {
		t.Fatal(err)
	}
	waitFor("running service", 15*time.Second, func() bool { return status().Running && events("started") == 1 })
	if status().PID == 0 {
		t.Fatal("no process ID")
	}
	if err := manager.Stop(ctx, Agent); err != nil {
		t.Fatal(err)
	}
	waitFor("clean stop", 5*time.Second, func() bool { return !status().Running && events("stopped") == 1 })
	if code := status().ExitCode; code != 0 {
		t.Fatalf("a requested stop ended with code %d", code)
	}

	// Longer than the restart delay of every service manager.
	const restart = 45 * time.Second
	setMode("refuse")
	_ = manager.Start(ctx, Agent) // Windows reports the immediate stop as an error.
	waitFor("refusal", 15*time.Second, func() bool { return !status().Running && events("started") == 1 })
	time.Sleep(restart)
	if n := events("started"); n != 1 {
		t.Fatalf("restarted %d times after a refusal", n-1)
	}
	if code := status().ExitCode; code != ExitRefused && runtime.GOOS != "darwin" {
		t.Fatalf("refusal shows exit code %d", code)
	}
	if err := manager.Stop(ctx, Agent); err != nil {
		t.Fatal(err)
	}

	setMode("crash")
	_ = manager.Start(ctx, Agent)
	waitFor("restart after a crash", 2*restart, func() bool { return events("started") >= 2 })

	if err := manager.Uninstall(ctx, Agent); err != nil {
		t.Fatal(err)
	}
	if s := status(); s.Registered || s.Running {
		t.Fatalf("still registered: %+v", s)
	}
}

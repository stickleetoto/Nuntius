package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"nuntius/internal/osservice"
)

type fakeManager struct {
	calls   []string
	defined osservice.Definition
	status  osservice.Status
}

func (m *fakeManager) Install(_ context.Context, d osservice.Definition) error {
	m.calls, m.defined = append(m.calls, "install"), d
	return nil
}

func (m *fakeManager) Uninstall(context.Context, string) error {
	m.calls = append(m.calls, "uninstall")
	return nil
}

func (m *fakeManager) Start(context.Context, string) error {
	m.calls = append(m.calls, "start")
	return nil
}

func (m *fakeManager) Stop(context.Context, string) error {
	m.calls = append(m.calls, "stop")
	return nil
}

func (m *fakeManager) Status(_ context.Context, role string) (osservice.Status, error) {
	status := m.status
	status.Role = role
	return status, nil
}

func serviceApp(t *testing.T) (*App, *fakeManager, *bytes.Buffer) {
	t.Helper()
	manager := &fakeManager{}
	old := newServices
	newServices = func(bool) (osservice.Manager, error) { return manager, nil }
	t.Cleanup(func() { newServices = old })
	out := &bytes.Buffer{}
	return &App{out: out, err: out, root: t.TempDir()}, manager, out
}

func TestServiceInstallStartsNothing(t *testing.T) {
	app, manager, out := serviceApp(t)
	if err := app.Run(context.Background(), []string{"service", "install", "agent"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(manager.calls, []string{"install"}) || !strings.Contains(out.String(), "not running yet") {
		t.Fatalf("calls %q, output %s", manager.calls, out)
	}
	if d := manager.defined; d.Role != "agent" || !filepath.IsAbs(d.Executable) || !filepath.IsAbs(d.Home) {
		t.Fatalf("unexpected definition %+v", d)
	}
	for _, action := range []string{"start", "stop", "uninstall"} {
		if err := app.Run(context.Background(), []string{"service", action, "agent"}); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(manager.calls, []string{"install", "start", "stop", "uninstall"}) {
		t.Fatalf("calls %q", manager.calls)
	}
}

func TestServiceStatus(t *testing.T) {
	app, manager, out := serviceApp(t)
	manager.status = osservice.Status{Registered: true, ExitCode: osservice.ExitRefused}
	if err := app.Run(context.Background(), []string{"service", "status", "agent"}); err != nil || !strings.Contains(out.String(), "refused permanently") {
		t.Fatalf("%v: %s", err, out)
	}
	for program, warned := range map[string]bool{"": true, "/usr/bin/nuntius": false} {
		out.Reset()
		manager.status = osservice.Status{Registered: true, Running: true, PID: 7, Executable: program}
		if err := app.Run(context.Background(), []string{"service", "status", "agent"}); err != nil || strings.Contains(out.String(), "registration was edited") != warned {
			t.Fatalf("program %q: %v: %s", program, err, out)
		}
	}
	out.Reset()
	if err := app.Run(context.Background(), []string{"service", "status", "--json"}); err != nil {
		t.Fatal(err)
	}
	var statuses []osservice.Status
	if err := json.Unmarshal(out.Bytes(), &statuses); err != nil || len(statuses) != 2 || statuses[1].Role != "hub" {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestServiceRejectsBadArguments(t *testing.T) {
	app, manager, _ := serviceApp(t)
	for _, args := range []string{"", "install", "start mcp", "restart agent", "install agent hub", "install agent --user"} {
		if err := app.Run(context.Background(), append([]string{"service"}, strings.Fields(args)...)); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
	if len(manager.calls) != 0 {
		t.Fatalf("calls %q", manager.calls)
	}
}

func TestStablePath(t *testing.T) {
	for path, want := range map[string]string{
		"/opt/homebrew/Cellar/nuntius/0.9.0/bin/nuntius": "/opt/homebrew/opt/nuntius/bin/nuntius",
		"/usr/local/bin/nuntius":                         "/usr/local/bin/nuntius",
	} {
		if got := stablePath(path); got != want {
			t.Errorf("%s became %s", path, got)
		}
	}
}

func TestRoleRefusalExitCode(t *testing.T) {
	app, _, _ := serviceApp(t)
	err := app.runRole(context.Background(), osservice.Agent, func(context.Context) error {
		return fmt.Errorf("device revoked: %w", osservice.ErrRefused)
	})
	if exitCode(err) != 78 {
		t.Fatalf("a refusal ends with %d", exitCode(err))
	}
	if code := exitCode(errors.New("network down")); code != 1 {
		t.Fatalf("an ordinary failure ends with %d", code)
	}
}

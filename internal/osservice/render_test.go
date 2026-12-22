package osservice

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"flag"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite golden files")

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("%s differs:\n%s", name, got)
	}
}

func must(t *testing.T, text string, err error) string {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	return text
}

var (
	userAgent = Definition{Role: Agent, Executable: "/home/user/my apps/100%/nuntius", Home: "/home/user/.config/Nuntius"}
	systemHub = Definition{Role: Hub, Executable: "/usr/bin/nuntius", Home: linuxHome, System: true}
	macAgent  = Definition{Role: Agent, Executable: "/opt/homebrew/bin/nuntius", Home: "/Users/user/Library/A & B/Nuntius"}
	winAgent  = Definition{Role: Agent, Executable: `C:\Program Files\Nuntius\nuntius.exe`, Home: `C:\ProgramData\Nuntius`, System: true}
)

func TestGoldenDefinitions(t *testing.T) {
	unit, err := SystemdUnit(userAgent)
	golden(t, "agent-user.service", must(t, unit, err))
	unit, err = SystemdUnit(systemHub)
	golden(t, "hub-system.service", must(t, unit, err))
	systemAgent := systemHub
	systemAgent.Role = Agent
	unit, err = SystemdUnit(systemAgent)
	golden(t, "agent-system.service", must(t, unit, err))
	plist, err := LaunchdPlist(macAgent)
	golden(t, "agent.plist", must(t, plist, err))
	service, err := WindowsDefinition(winAgent)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.MarshalIndent(service, "", "  ")
	golden(t, "agent-windows.json", must(t, string(data)+"\n", err))
}

func TestDefinitionsReadBack(t *testing.T) {
	unit, _ := SystemdUnit(userAgent)
	if exe, home := parseUnit(unit); exe != userAgent.Executable || home != userAgent.Home {
		t.Fatalf("unit gave %q %q", exe, home)
	}
	plist, _ := LaunchdPlist(macAgent)
	if exe, home := parsePlist(plist); exe != macAgent.Executable || home != macAgent.Home {
		t.Fatalf("plist gave %q %q", exe, home)
	}
	decoder := xml.NewDecoder(strings.NewReader(plist))
	for {
		if _, err := decoder.Token(); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
	}
}

// A registration with options of its own still belongs to the program, or an
// update would skip its service.
func TestOptionsDoNotHideTheProgram(t *testing.T) {
	for line, want := range map[string]string{
		`ExecStart="/usr/local/bin/nuntius" hub serve --listen 192.0.2.1:8743 --allow-remote`: "/usr/local/bin/nuntius",
		`ExecStart=/usr/local/bin/nuntius agent run --interval 1m`:                            "/usr/local/bin/nuntius",
		`ExecStart="/opt/my apps/100%%/nuntius" agent run`:                                    "/opt/my apps/100%/nuntius",
		`ExecStart="/usr/bin/other" agent runner`:                                             "",
		`ExecStart=/bin/sh -c "sleep 1"`:                                                      "",
	} {
		if got, home := parseUnit("[Service]\n" + line + "\nEnvironment=\"NUNTIUS_HOME=/var/lib/nuntius\"\n"); got != want || home != linuxHome {
			t.Errorf("%s gave %q in %q", line, got, home)
		}
	}
	for command, want := range map[string]string{
		`"C:\Program Files\Nuntius\nuntius.exe" hub serve --listen 192.0.2.1:8743`: `C:\Program Files\Nuntius\nuntius.exe`,
		`C:\Nuntius\nuntius.exe agent run`:                                         `C:\Nuntius\nuntius.exe`,
		`"C:\other.exe" agent runner`:                                              "",
	} {
		if got := firstMatch(windowsCommand, command); got != want {
			t.Errorf("%s gave %q", command, got)
		}
	}
}

func TestRefusalDoesNotRestart(t *testing.T) {
	for _, d := range []Definition{userAgent, systemHub} {
		unit, _ := SystemdUnit(d)
		if !strings.Contains(unit, "\nRestart=on-failure\n") || !strings.Contains(unit, "\nRestartPreventExitStatus=78\n") {
			t.Errorf("unit restarts after a refusal:\n%s", unit)
		}
	}
}

func TestUnsafeDefinitionsFail(t *testing.T) {
	systemd := func(d Definition) error { _, err := SystemdUnit(d); return err }
	launchd := func(d Definition) error { _, err := LaunchdPlist(d); return err }
	windows := func(d Definition) error { _, err := WindowsDefinition(d); return err }
	change := func(d Definition, f func(*Definition)) Definition { f(&d); return d }
	for name, err := range map[string]error{
		"unknown role":          systemd(change(userAgent, func(d *Definition) { d.Role = "mcp" })),
		"unit line injection":   systemd(change(userAgent, func(d *Definition) { d.Home = "/a\nExecStart=/bin/sh" })),
		"unit quote":            systemd(change(userAgent, func(d *Definition) { d.Executable = `/a" -x "` })),
		"unit variable":         systemd(change(userAgent, func(d *Definition) { d.Executable = "/a/$HOME" })),
		"relative path":         systemd(change(userAgent, func(d *Definition) { d.Executable = "nuntius" })),
		"system from home":      systemd(change(systemHub, func(d *Definition) { d.Executable = "/home/user/nuntius" })),
		"system in other state": systemd(change(systemHub, func(d *Definition) { d.Home = "/srv/x" })),
		"mac system":            launchd(change(macAgent, func(d *Definition) { d.System = true })),
		"mac relative":          launchd(change(macAgent, func(d *Definition) { d.Home = "x" })),
		"windows user profile":  windows(change(winAgent, func(d *Definition) { d.Executable = `c:\users\user\nuntius.exe` })),
		"windows share":         windows(change(winAgent, func(d *Definition) { d.Executable = `\\host\share\nuntius.exe` })),
		"windows variable":      windows(change(winAgent, func(d *Definition) { d.Executable = `C:\Tools\%TEMP%\nuntius.exe` })),
		"windows quote":         windows(change(winAgent, func(d *Definition) { d.Executable = `C:\a" x "\nuntius.exe` })),
	} {
		if err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// systemd-analyze only reads the files.
func TestSystemdAcceptsUnits(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs systemd-analyze")
	}
	if _, err := exec.LookPath("systemd-analyze"); err != nil {
		t.Skip("needs systemd-analyze")
	}
	for _, role := range Roles {
		for _, system := range []bool{false, true} {
			d := Definition{Role: role, Executable: "/bin/true", Home: linuxHome, System: system}
			unit, err := SystemdUnit(d)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), unitName(role))
			if err := os.WriteFile(path, []byte(unit), 0o644); err != nil {
				t.Fatal(err)
			}
			scope := "--user"
			if system {
				scope = "--system"
			}
			output, err := exec.Command("systemd-analyze", scope, "verify", path).CombinedOutput()
			if err != nil && !strings.Contains(string(output), unitName(role)) {
				t.Skipf("systemd-analyze does not work here: %v: %s", err, output)
			}
			if strings.Contains(string(output), unitName(role)) {
				t.Errorf("%s %s: %s", scope, role, output)
			}
		}
	}
}

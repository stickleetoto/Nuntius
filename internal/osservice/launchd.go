package osservice

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"nuntius/internal/storage/atomicfile"
)

// launchd can only restart on every failure or on none. The service reads this
// variable and turns a permanent refusal into a successful exit.
const supervisorVariable, launchdSupervisor = "NUNTIUS_SUPERVISOR", "launchd"

func launchdLabel(role string) string { return "io.github.stickleetoto.nuntius." + role }

// LaunchdPlist renders a LaunchAgent. launchd loads it at login unless the
// service was disabled, which Install does.
func LaunchdPlist(d Definition) (string, error) {
	if err := d.check(); err != nil {
		return "", err
	}
	if d.System {
		return "", errors.New("on macOS only a service of the current user is supported")
	}
	if !strings.HasPrefix(d.Executable, "/") || !strings.HasPrefix(d.Home, "/") {
		return "", errors.New("a LaunchAgent needs absolute paths")
	}
	escape := func(s string) string {
		var b bytes.Buffer
		_ = xml.EscapeText(&b, []byte(s))
		return b.String()
	}
	var arguments strings.Builder
	for _, argument := range append([]string{d.Executable}, d.arguments()...) {
		fmt.Fprintf(&arguments, "\t\t<string>%s</string>\n", escape(argument))
	}
	log := escape(d.Home + "/logs/nuntius-" + d.Role + ".log")
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
%s	</array>
	<key>EnvironmentVariables</key>
	<dict>
		<key>NUNTIUS_HOME</key>
		<string>%s</string>
		<key>%s</key>
		<string>%s</string>
	</dict>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
	<key>ThrottleInterval</key>
	<integer>30</integer>
	<key>ExitTimeOut</key>
	<integer>30</integer>
	<key>ProcessType</key>
	<string>Background</string>
	<key>Umask</key>
	<integer>63</integer>
	<key>StandardOutPath</key>
	<string>%s</string>
	<key>StandardErrorPath</key>
	<string>%s</string>
</dict>
</plist>
`, launchdLabel(d.Role), arguments.String(), escape(d.Home), supervisorVariable, launchdSupervisor, log, log), nil
}

var (
	plistExecutable = regexp.MustCompile(`<key>ProgramArguments</key>\s*<array>\s*<string>([^<]+)</string>`)
	plistHome       = regexp.MustCompile(`<key>NUNTIUS_HOME</key>\s*<string>([^<]+)</string>`)
	launchdPID      = regexp.MustCompile(`(?m)^\s*pid = (\d+)$`)
	launchdExit     = regexp.MustCompile(`(?m)^\s*last exit code = (\d+)`)
)

func parsePlist(text string) (executable, home string) {
	return html.UnescapeString(firstMatch(plistExecutable, text)), html.UnescapeString(firstMatch(plistHome, text))
}

func firstMatch(pattern *regexp.Regexp, text string) string {
	if m := pattern.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	return ""
}

type launchd struct {
	dir string
	uid int
	run runner
}

func newLaunchd(system bool) (Manager, error) {
	if system {
		return nil, errors.New("on macOS only a service of the current user is supported")
	}
	if os.Geteuid() == 0 {
		return nil, errors.New("a LaunchAgent belongs to the logged-in user: run this without sudo")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return &launchd{dir: filepath.Join(home, "Library", "LaunchAgents"), uid: os.Getuid(), run: runCommand}, nil
}

func (l *launchd) path(role string) string { return filepath.Join(l.dir, launchdLabel(role)+".plist") }

func (l *launchd) domain() string { return "gui/" + strconv.Itoa(l.uid) }

func (l *launchd) target(role string) string { return l.domain() + "/" + launchdLabel(role) }

func (l *launchd) registered(role string) (bool, error) {
	_, err := os.Lstat(l.path(role))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (l *launchd) Install(ctx context.Context, d Definition) error {
	plist, err := LaunchdPlist(d)
	if err != nil {
		return err
	}
	if ok, err := l.registered(d.Role); err != nil {
		return err
	} else if ok {
		return alreadyRegistered(d.Role)
	}
	// Disabled before the file exists, a login in between cannot start it.
	if _, err := l.run(ctx, "launchctl", "disable", l.target(d.Role)); err != nil {
		return err
	}
	if err := os.MkdirAll(l.dir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(d.Home, "logs"), 0o700); err != nil {
		return err
	}
	return atomicfile.Write(l.path(d.Role), []byte(plist), 0o644)
}

func (l *launchd) Uninstall(ctx context.Context, role string) error {
	if err := l.Stop(ctx, role); err != nil {
		return err
	}
	return os.Remove(l.path(role))
}

func (l *launchd) loaded(ctx context.Context, role string) (string, bool) {
	output, err := l.run(ctx, "launchctl", "print", l.target(role))
	return output, err == nil
}

func (l *launchd) Start(ctx context.Context, role string) error {
	if ok, err := l.registered(role); err != nil {
		return err
	} else if !ok {
		return notRegistered(role)
	}
	if _, err := l.run(ctx, "launchctl", "enable", l.target(role)); err != nil {
		return err
	}
	if _, ok := l.loaded(ctx, role); ok {
		_, err := l.run(ctx, "launchctl", "kickstart", l.target(role))
		return err
	}
	_, err := l.run(ctx, "launchctl", "bootstrap", l.domain(), l.path(role))
	return err
}

func (l *launchd) Stop(ctx context.Context, role string) error {
	if ok, err := l.registered(role); err != nil {
		return err
	} else if !ok {
		return notRegistered(role)
	}
	if _, err := l.run(ctx, "launchctl", "disable", l.target(role)); err != nil {
		return err
	}
	if _, ok := l.loaded(ctx, role); !ok {
		return nil
	}
	if _, err := l.run(ctx, "launchctl", "bootout", l.target(role)); err != nil {
		return err
	}
	// bootout returns before the process ends, and a new bootstrap would fail until then.
	for {
		if _, ok := l.loaded(ctx, role); !ok {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the %s service did not stop: %w", role, ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (l *launchd) Status(ctx context.Context, role string) (Status, error) {
	status := Status{Role: role}
	ok, err := l.registered(role)
	if err != nil || !ok {
		return status, err
	}
	status.Registered = true
	text, err := os.ReadFile(l.path(role))
	if err != nil {
		return status, err
	}
	status.Executable, status.Home = parsePlist(string(text))
	if output, ok := l.loaded(ctx, role); ok {
		status.PID, _ = strconv.Atoi(firstMatch(launchdPID, output))
		status.Running = status.PID != 0
		if !status.Running {
			status.ExitCode, _ = strconv.Atoi(firstMatch(launchdExit, output))
		}
	}
	return status, nil
}

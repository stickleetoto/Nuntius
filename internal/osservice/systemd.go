package osservice

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"nuntius/internal/storage/atomicfile"
)

const (
	linuxHome = "/var/lib/nuntius"
	// LinuxAccount runs system services. Packages create it.
	LinuxAccount = "nuntius"
)

// userHardening works without user namespaces, which some distributions
// forbid to unprivileged service managers.
const userHardening = `NoNewPrivileges=yes
LockPersonality=yes
MemoryDenyWriteExecute=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK
SystemCallArchitectures=native
`

const systemHardening = `ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectClock=yes
ProtectControlGroups=yes
ProtectHostname=yes
ProtectKernelLogs=yes
ProtectKernelModules=yes
ProtectKernelTunables=yes
RestrictNamespaces=yes
SystemCallFilter=@system-service
SystemCallErrorNumber=EPERM
`

// systemRights keeps the two roles apart although they share an account. Debian
// and Ubuntu let ping run only with CAP_NET_RAW, which the approved checks of
// the agent need. Without packet sockets it does not allow capturing traffic. A path that is
// missing at the start would stay visible later, so StateDirectory creates both.
var systemRights = map[string]string{
	Agent: "CapabilityBoundingSet=CAP_NET_RAW\nAmbientCapabilities=CAP_NET_RAW\nInaccessiblePaths=" + linuxHome + "/hub\n",
	Hub:   "CapabilityBoundingSet=\nAmbientCapabilities=\nInaccessiblePaths=" + linuxHome + "/agent\n",
}

// SystemdUnit renders the unit file of a service.
func SystemdUnit(d Definition) (string, error) {
	if err := d.check(); err != nil {
		return "", err
	}
	for _, path := range []string{d.Executable, d.Home} {
		if !strings.HasPrefix(path, "/") || strings.ContainsAny(path, `\$'`) {
			return "", fmt.Errorf("a systemd unit cannot use the path %q", path)
		}
	}
	if d.System {
		if d.Home != linuxHome {
			return "", fmt.Errorf("the system service keeps its state in %s", linuxHome)
		}
		for _, private := range []string{"/home/", "/root/", "/run/user/", "/tmp/", "/var/tmp/"} {
			if strings.HasPrefix(d.Executable, private) {
				return "", fmt.Errorf("a system service cannot run a program below %s: copy it to /usr/local/bin first", private)
			}
		}
	}
	escape := func(s string) string { return strings.ReplaceAll(s, "%", "%%") }

	var b strings.Builder
	fmt.Fprintf(&b, "[Unit]\nDescription=%s\nDocumentation=https://github.com/stickleetoto/Nuntius\n", d.description())
	if d.System {
		b.WriteString("Wants=network-online.target\nAfter=network-online.target\n")
	}
	b.WriteString("StartLimitIntervalSec=0\n\n[Service]\nType=exec\n")
	fmt.Fprintf(&b, "ExecStart=\"%s\" %s\n", escape(d.Executable), strings.Join(d.arguments(), " "))
	fmt.Fprintf(&b, "Environment=\"NUNTIUS_HOME=%s\"\n", escape(d.Home))
	if d.System {
		fmt.Fprintf(&b, "EnvironmentFile=-/etc/nuntius/nuntius.env\nUser=%s\nGroup=%s\nStateDirectory=nuntius nuntius/agent nuntius/hub\nStateDirectoryMode=0700\n", LinuxAccount, LinuxAccount)
	}
	fmt.Fprintf(&b, "Restart=on-failure\nRestartSec=30\nRestartPreventExitStatus=%d\nTimeoutStopSec=30\nUMask=0077\n%s", ExitRefused, userHardening)
	target := "default.target"
	if d.System {
		b.WriteString(systemRights[d.Role] + systemHardening)
		target = "multi-user.target"
	}
	fmt.Fprintf(&b, "\n[Install]\nWantedBy=%s\n", target)
	return b.String(), nil
}

var (
	// Somebody may have added options or left out the quotes.
	unitExecutable = regexp.MustCompile(`(?m)^ExecStart="?([^"\n]+?)"? (?:agent run|hub serve)(?:[ \t].*)?$`)
	unitHome       = regexp.MustCompile(`(?m)^Environment="NUNTIUS_HOME=([^"]+)"$`)
)

func parseUnit(text string) (executable, home string) {
	unescape := func(s string) string { return strings.ReplaceAll(s, "%%", "%") }
	return unescape(firstMatch(unitExecutable, text)), unescape(firstMatch(unitHome, text))
}

type systemd struct {
	system bool
	dir    string
	// packaged are the directories with the units of a deb or rpm.
	packaged []string
	run      runner
	// lookup finds the account of system services.
	lookup func(name string) error
	// check refuses a program that others can replace.
	check func(program string) error
}

func newSystemd(system bool) (Manager, error) {
	dir, packaged := "/etc/systemd/system", []string{"/usr/lib/systemd/system", "/lib/systemd/system"}
	if !system {
		packaged = nil
		config, err := os.UserConfigDir()
		if err != nil {
			return nil, err
		}
		dir = filepath.Join(config, "systemd", "user")
	}
	return &systemd{system: system, dir: dir, packaged: packaged, run: runCommand, check: checkProgram, lookup: func(name string) error {
		_, err := user.Lookup(name)
		return err
	}}, nil
}

func unitName(role string) string { return "nuntius-" + role + ".service" }

func (s *systemd) path(role string) string { return filepath.Join(s.dir, unitName(role)) }

// exists avoids asking systemd on machines and accounts that do not run it.
func (s *systemd) exists(role string) bool {
	return hasUnit(role, s.dir) || hasUnit(role, s.packaged...)
}

func hasUnit(role string, dirs ...string) bool {
	return slices.ContainsFunc(dirs, func(dir string) bool {
		_, err := os.Lstat(filepath.Join(dir, unitName(role)))
		return err == nil
	})
}

func (s *systemd) systemctl(ctx context.Context, args ...string) (string, error) {
	if !s.system {
		args = append([]string{"--user"}, args...)
	}
	return s.run(ctx, "systemctl", args...)
}

func (s *systemd) Install(ctx context.Context, d Definition) error {
	d.System = s.system
	unit, err := SystemdUnit(d)
	if err != nil {
		return err
	}
	if hasUnit(d.Role, s.packaged...) {
		return fmt.Errorf("the installed package already registers the %s service: sudo nuntius service start %s --system", d.Role, d.Role)
	}
	if s.system {
		if err := s.check(d.Executable); err != nil {
			return err
		}
		if err := s.lookup(LinuxAccount); err != nil {
			return fmt.Errorf("the system service needs its own account: sudo useradd --system --user-group --home-dir %s --shell /usr/sbin/nologin %s", linuxHome, LinuxAccount)
		}
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	if err := atomicfile.Create(s.path(d.Role), []byte(unit), 0o644); errors.Is(err, os.ErrExist) {
		return alreadyRegistered(d.Role)
	} else if err != nil {
		return err
	}
	if _, err = s.systemctl(ctx, "daemon-reload"); err != nil {
		return errors.Join(err, os.Remove(s.path(d.Role)))
	}
	return nil
}

func (s *systemd) Uninstall(ctx context.Context, role string) error {
	if _, err := os.Lstat(s.path(role)); errors.Is(err, os.ErrNotExist) {
		if hasUnit(role, s.packaged...) {
			return fmt.Errorf("the %s service belongs to the installed package and disappears with it: turn it off with sudo nuntius service stop %s --system", role, role)
		}
		return notRegistered(role)
	}
	if err := s.Stop(ctx, role); err != nil {
		return err
	}
	if err := os.Remove(s.path(role)); err != nil {
		return err
	}
	_, err := s.systemctl(ctx, "daemon-reload")
	return err
}

func (s *systemd) Start(ctx context.Context, role string) error {
	if status, err := s.Status(ctx, role); err != nil {
		return err
	} else if !status.Registered {
		return notRegistered(role)
	}
	_, err := s.systemctl(ctx, "enable", "--now", unitName(role))
	return err
}

func (s *systemd) Stop(ctx context.Context, role string) error {
	if status, err := s.Status(ctx, role); err != nil {
		return err
	} else if !status.Registered {
		return notRegistered(role)
	}
	_, err := s.systemctl(ctx, "disable", "--now", unitName(role))
	return err
}

func (s *systemd) Status(ctx context.Context, role string) (Status, error) {
	status := Status{Role: role, System: s.system}
	if !s.exists(role) {
		return status, nil
	}
	output, err := s.systemctl(ctx, "show", unitName(role), "--property=LoadState,ActiveState,MainPID,ExecMainStatus,FragmentPath")
	if err != nil {
		return status, err
	}
	values := map[string]string{}
	for _, line := range strings.Split(output, "\n") {
		name, value, _ := strings.Cut(line, "=")
		values[name] = value
	}
	status.Registered = values["LoadState"] == "loaded"
	status.Running = values["ActiveState"] == "active"
	if status.Running {
		status.PID, _ = strconv.Atoi(values["MainPID"])
	} else {
		status.ExitCode, _ = strconv.Atoi(values["ExecMainStatus"])
	}
	if path := values["FragmentPath"]; path != "" {
		text, err := os.ReadFile(path)
		if err != nil {
			return status, err
		}
		status.Executable, status.Home = parseUnit(string(text))
	}
	return status, nil
}

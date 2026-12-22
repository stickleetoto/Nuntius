package platform

import (
	"context"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"nuntius/internal/core/model"
)

type EnvironmentProbe struct{}

func (EnvironmentProbe) InspectEnvironment(ctx context.Context, identifiers bool) (model.EnvironmentReport, error) {
	r := model.EnvironmentReport{CapturedAt: time.Now().UTC(), OS: runtime.GOOS, Links: []model.Link{}, ProxyVariables: proxyVariables(os.Getenv), Firewalls: []model.Firewall{}}
	collectLinks(&r, net.Interfaces)
	switch runtime.GOOS {
	case "darwin":
		macEnvironment(ctx, &r, identifiers)
	case "windows":
		windowsEnvironment(ctx, &r, identifiers)
	case "linux":
		linuxEnvironment(ctx, &r, identifiers)
	}
	return r, ctx.Err()
}

// Only expose the names of configured variables, including bypass settings.
func proxyVariables(get func(string) string) []string {
	names := []string{}
	for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY"} {
		if strings.TrimSpace(get(key)) != "" || strings.TrimSpace(get(strings.ToLower(key))) != "" {
			names = append(names, key)
		}
	}
	return names
}

// Optional tools can be missing or restricted. Never return their raw stderr.
func inspectCommand(ctx context.Context, name string, args ...string) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err == nil
}

func collectLinks(r *model.EnvironmentReport, list func() ([]net.Interface, error)) {
	ifs, err := list()
	if err != nil {
		r.Warnings = append(r.Warnings, "Interface details unavailable: "+err.Error())
		return
	}
	for _, iface := range ifs {
		r.Links = append(r.Links, model.Link{Name: iface.Name, Index: iface.Index, Up: iface.Flags&net.FlagUp != 0, MTU: iface.MTU})
	}
}

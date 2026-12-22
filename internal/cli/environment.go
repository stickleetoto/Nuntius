package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

func (a *App) runEnvironment(ctx context.Context, args []string, jsonMode bool) error {
	show := len(args) == 1 && args[0] == "--show-wifi"
	if len(args) != 0 && !show {
		return errors.New("usage: nuntius env [--show-wifi] [--json]")
	}
	r, err := a.environment.Inspect(ctx, show)
	if err != nil {
		return err
	}
	if jsonMode {
		return a.printValue(r, true)
	}
	fmt.Fprintf(a.out, "Network environment (%s)  %s\n", r.OS, r.CapturedAt.Local().Format(time.RFC3339))
	for _, l := range r.Links {
		state := "down"
		if l.Up {
			state = "up"
		}
		fmt.Fprintf(a.out, "  %q  %s  MTU %d", l.Name, state, l.MTU)
		if l.SpeedMbps > 0 {
			fmt.Fprintf(a.out, "  %g Mbps", l.SpeedMbps)
		}
		if l.DHCPv4 != "" {
			fmt.Fprintf(a.out, "  DHCPv4 %s", l.DHCPv4)
		}
		if l.VPNHint != "" {
			fmt.Fprintf(a.out, "  possible tunnel (%s)", l.VPNHint)
		}
		if w := l.WiFi; w != nil {
			fmt.Fprint(a.out, "  Wi-Fi")
			if w.Signal != "" {
				fmt.Fprintf(a.out, "  signal %q", w.Signal)
			}
			if w.FrequencyMHz > 0 {
				fmt.Fprintf(a.out, "  %d MHz", w.FrequencyMHz)
			}
			if w.Channel > 0 {
				fmt.Fprintf(a.out, "  channel %d", w.Channel)
			}
			if w.SSID != "" {
				fmt.Fprintf(a.out, "  SSID %q", w.SSID)
			}
			if w.BSSID != "" {
				fmt.Fprintf(a.out, "  BSSID %q", w.BSSID)
			}
		}
		fmt.Fprintln(a.out)
	}
	variables := strings.Join(r.ProxyVariables, ", ")
	if variables == "" {
		variables = "none detected"
	}
	fmt.Fprintln(a.out, "Proxy variables:", variables)
	for _, fw := range r.Firewalls {
		fmt.Fprintf(a.out, "Firewall %q: %s\n", fw.Name, fw.State)
	}
	for _, warning := range r.Warnings {
		fmt.Fprintln(a.out, "Warning:", warning)
	}
	return nil
}

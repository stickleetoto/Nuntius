package platform

import (
	"context"
	"regexp"
	"strconv"
	"strings"

	"nuntius/internal/core/model"
)

func macEnvironment(ctx context.Context, r *model.EnvironmentReport, identifiers bool) {
	ports, _ := inspectCommand(ctx, "networksetup", "-listallhardwareports")
	wifi := wifiDevices(ports)
	for i := range r.Links {
		l := &r.Links[i]
		if !l.Up || !strings.HasPrefix(l.Name, "en") || ctx.Err() != nil {
			continue
		}
		if out, ok := inspectCommand(ctx, "ipconfig", "getpacket", l.Name); ok && out != "" {
			l.DHCPv4 = "lease"
		}
		if out, ok := inspectCommand(ctx, "ifconfig", l.Name); ok {
			l.SpeedMbps = macMediaSpeed(out)
		}
		if wifi[l.Name] {
			l.WiFi = &model.WiFi{}
			if identifiers {
				out, ok := inspectCommand(ctx, "networksetup", "-getairportnetwork", l.Name)
				if ok && strings.HasPrefix(out, "Current Wi-Fi Network: ") {
					l.WiFi.SSID = strings.TrimPrefix(out, "Current Wi-Fi Network: ")
				}
				if l.WiFi.SSID == "" {
					r.Warnings = append(r.Warnings, "macOS did not return the current Wi-Fi name.")
				}
			}
		}
	}
	if out, ok := inspectCommand(ctx, "/usr/libexec/ApplicationFirewall/socketfilterfw", "--getglobalstate"); ok {
		state := "unknown"
		if strings.Contains(out, "Firewall is enabled") {
			state = "enabled"
		} else if strings.Contains(out, "Firewall is disabled") {
			state = "disabled"
		}
		r.Firewalls = append(r.Firewalls, model.Firewall{Name: "macOS application firewall", State: state})
	}
}

func wifiDevices(ports string) map[string]bool {
	devices := map[string]bool{}
	wifi := false
	for _, line := range strings.Split(ports, "\n") {
		if strings.HasPrefix(line, "Hardware Port: ") {
			wifi = line == "Hardware Port: Wi-Fi" || line == "Hardware Port: AirPort"
		}
		if wifi && strings.HasPrefix(line, "Device: ") {
			devices[strings.TrimPrefix(line, "Device: ")] = true
		}
	}
	return devices
}

// hardwarePortKinds reads networksetup output. Port names stay in English on
// localized systems except for user-renamed services, which are not listed here.
func hardwarePortKinds(ports string) map[string]model.LinkKind {
	kinds := map[string]model.LinkKind{}
	var kind model.LinkKind
	for _, line := range strings.Split(ports, "\n") {
		if name, ok := strings.CutPrefix(line, "Hardware Port: "); ok {
			switch {
			case name == "Wi-Fi" || name == "AirPort":
				kind = model.LinkWiFi
			case strings.Contains(name, "Bridge"):
				kind = model.LinkVirtual
			case strings.Contains(name, "Ethernet") || strings.Contains(name, "LAN"):
				kind = model.LinkEthernet
			default:
				kind = model.LinkOther
			}
		}
		if device, ok := strings.CutPrefix(line, "Device: "); ok && kind != "" {
			kinds[device] = kind
		}
	}
	return kinds
}

var mediaRate = regexp.MustCompile(`(?mi)^\s*media:.*?\b([0-9]+(?:\.[0-9]+)?)(g?)base`)

func macMediaSpeed(out string) float64 {
	m := mediaRate.FindStringSubmatch(out)
	if m == nil {
		return 0
	}
	speed, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0
	}
	if strings.EqualFold(m[2], "g") {
		speed *= 1000
	}
	return speed
}

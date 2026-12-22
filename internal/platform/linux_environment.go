package platform

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"nuntius/internal/core/model"
)

func linuxEnvironment(ctx context.Context, r *model.EnvironmentReport, identifiers bool) {
	for i := range r.Links {
		l := &r.Links[i]
		if !l.Up || l.Name == "lo" || ctx.Err() != nil {
			continue
		}
		dir := filepath.Join("/sys/class/net", l.Name)
		if raw, err := os.ReadFile(filepath.Join(dir, "speed")); err == nil {
			if speed, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64); err == nil && speed > 0 {
				l.SpeedMbps = float64(speed)
			}
		}
		if _, err := os.Stat(filepath.Join(dir, "wireless")); err == nil {
			l.WiFi = &model.WiFi{}
			if out, ok := inspectCommand(ctx, "iw", "dev", l.Name, "link"); ok {
				parseIWLink(out, l, identifiers)
			} else {
				r.Warnings = append(r.Warnings, "Wi-Fi details unavailable from iw.")
			}
		}
		if out, ok := inspectCommand(ctx, "nmcli", "-g", "DHCP4.OPTION", "device", "show", l.Name); ok && out != "" {
			l.DHCPv4 = "lease"
		}
	}
	if out, ok := inspectCommand(ctx, "firewall-cmd", "--state"); ok && out == "running" {
		r.Firewalls = append(r.Firewalls, model.Firewall{Name: "firewalld", State: "running"})
	}
	if out, ok := inspectCommand(ctx, "ufw", "status"); ok {
		line, _, _ := strings.Cut(out, "\n")
		if line == "Status: active" || line == "Status: inactive" {
			r.Firewalls = append(r.Firewalls, model.Firewall{Name: "ufw", State: strings.TrimPrefix(line, "Status: ")})
		}
	}
}

func parseIWLink(out string, l *model.Link, identifiers bool) {
	wifi := &model.WiFi{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Connected to ") && identifiers {
			wifi.BSSID, _, _ = strings.Cut(strings.TrimPrefix(line, "Connected to "), " ")
		}
		key, value, ok := strings.Cut(line, ": ")
		if !ok {
			continue
		}
		switch key {
		case "SSID":
			if identifiers {
				wifi.SSID = value
			}
		case "signal":
			wifi.Signal = value
		case "freq":
			wifi.FrequencyMHz, _ = strconv.Atoi(value)
		case "tx bitrate":
			rate, unit, _ := strings.Cut(value, " ")
			if strings.HasPrefix(unit, "MBit/s") {
				if v, err := strconv.ParseFloat(rate, 64); err == nil && v > 0 && v < 1e9 {
					l.SpeedMbps = v
				}
			}
		}
	}
	l.WiFi = wifi
}

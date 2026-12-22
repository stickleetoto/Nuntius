package service

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
)

type EnvironmentService struct{ Probe port.EnvironmentProbe }

var tunnelName = regexp.MustCompile(`(?i)^(tailscale|zerotier|wireguard|openvpn|utun|tun|tap|wg|zt)([0-9]|[ _.-]|$)`)

func (s EnvironmentService) Inspect(ctx context.Context, identifiers bool) (model.EnvironmentReport, error) {
	if s.Probe == nil {
		return model.EnvironmentReport{}, errors.New("environment probe unavailable")
	}
	if err := ctx.Err(); err != nil {
		return model.EnvironmentReport{}, err
	}
	report, err := s.Probe.InspectEnvironment(ctx, identifiers)
	if err != nil {
		return model.EnvironmentReport{}, err
	}
	if err := ctx.Err(); err != nil {
		return model.EnvironmentReport{}, err
	}
	for i := range report.Links {
		link := &report.Links[i]
		if parts := tunnelName.FindStringSubmatch(link.Name); parts != nil {
			link.VPNHint = strings.ToLower(parts[1])
		}
		if !identifiers && link.WiFi != nil {
			wifi := *link.WiFi
			wifi.SSID, wifi.BSSID = "", ""
			link.WiFi = &wifi
		}
	}
	if len(report.Firewalls) == 0 {
		report.Warnings = append(report.Warnings, "Firewall status unavailable. No supported provider reported its state.")
	}
	return report, nil
}

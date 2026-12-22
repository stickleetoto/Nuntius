package platform

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"nuntius/internal/core/model"
)

// Use numeric interface indices so translated adapter names do not affect joins.
// No names or arguments supplied by a client are interpolated into PowerShell.
const windowsReport = `
[Console]::OutputEncoding=[System.Text.Encoding]::UTF8
$ErrorActionPreference='SilentlyContinue'
$adapters=@(Get-NetAdapter | Select-Object ifIndex,TransmitLinkSpeed)
$dhcp=@(Get-NetIPInterface -AddressFamily IPv4 | Select-Object InterfaceIndex,@{n='Mode';e={$_.Dhcp.ToString()}})
$profiles=@(Get-NetFirewallProfile -PolicyStore ActiveStore | Select-Object Name,@{n='State';e={$_.Enabled.ToString()}})
[pscustomobject]@{Adapters=$adapters;Dhcp=$dhcp;Profiles=$profiles} | ConvertTo-Json -Compress -Depth 4`

func windowsEnvironment(ctx context.Context, r *model.EnvironmentReport, identifiers bool) {
	out, ok := inspectCommand(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", windowsReport)
	if !ok || !parseWindowsReport(out, r) {
		r.Warnings = append(r.Warnings, "PowerShell network details unavailable.")
	}
	// PowerShell decodes native output using the current console code page.
	wlan, ok := inspectCommand(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", `$lines = netsh wlan show interfaces; [Console]::OutputEncoding=[System.Text.Encoding]::UTF8; $lines`)
	if ok {
		parseWLAN(wlan, r, identifiers)
	}
	if identifiers && !hasSSID(r.Links) {
		r.Warnings = append(r.Warnings, "No Wi-Fi identity returned. Check the connection and Windows location permissions.")
	}
}

func hasSSID(links []model.Link) bool {
	for _, l := range links {
		if l.WiFi != nil && l.WiFi.SSID != "" {
			return true
		}
	}
	return false
}

func parseWindowsReport(out string, r *model.EnvironmentReport) bool {
	var raw struct {
		Adapters []struct {
			IfIndex           int
			TransmitLinkSpeed uint64
		}
		Dhcp []struct {
			InterfaceIndex int
			Mode           string
		}
		Profiles []struct{ Name, State string }
	}
	if json.Unmarshal([]byte(out), &raw) != nil {
		return false
	}
	links := make(map[int]*model.Link)
	for i := range r.Links {
		links[r.Links[i].Index] = &r.Links[i]
	}
	for _, a := range raw.Adapters {
		if l := links[a.IfIndex]; l != nil && a.TransmitLinkSpeed < 1<<63 {
			l.SpeedMbps = float64(a.TransmitLinkSpeed) / 1e6
		}
	}
	for _, d := range raw.Dhcp {
		if l := links[d.InterfaceIndex]; l != nil && (d.Mode == "Enabled" || d.Mode == "Disabled") {
			l.DHCPv4 = strings.ToLower(d.Mode)
		}
	}
	for _, p := range raw.Profiles {
		state := "unknown"
		switch p.State {
		case "True":
			state = "enabled"
		case "False":
			state = "disabled"
		}
		r.Firewalls = append(r.Firewalls, model.Firewall{Name: p.Name, State: state})
	}
	return len(raw.Adapters)+len(raw.Dhcp)+len(raw.Profiles) > 0
}

func parseWLAN(out string, r *model.EnvironmentReport, identifiers bool) {
	var wifi *model.WiFi
	for _, line := range strings.Split(out, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if key == "Name" || key == "이름" {
			wifi = nil
			for i := range r.Links {
				if strings.EqualFold(r.Links[i].Name, value) {
					wifi = &model.WiFi{}
					r.Links[i].WiFi = wifi
					break
				}
			}
			continue
		}
		if wifi == nil {
			continue
		}
		switch key {
		case "SSID":
			if identifiers {
				wifi.SSID = value
			}
		case "BSSID", "AP BSSID":
			if identifiers {
				wifi.BSSID = value
			}
		case "Signal", "신호":
			wifi.Signal = value
		case "Channel", "채널":
			wifi.Channel, _ = strconv.Atoi(value)
		}
	}
}

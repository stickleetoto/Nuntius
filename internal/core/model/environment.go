package model

import "time"

// EnvironmentReport stays separate from snapshots so optional identifiers
// cannot enter watch history, automatic snapshots, or regular info output.
type EnvironmentReport struct {
	CapturedAt     time.Time  `json:"captured_at"`
	OS             string     `json:"os"`
	Links          []Link     `json:"links"`
	ProxyVariables []string   `json:"proxy_variables"`
	Firewalls      []Firewall `json:"firewalls"`
	Warnings       []string   `json:"warnings,omitempty"`
}

type Link struct {
	Name      string  `json:"name"`
	Index     int     `json:"index"`
	Up        bool    `json:"up"`
	MTU       int     `json:"mtu"`
	SpeedMbps float64 `json:"speed_mbps,omitempty"`
	DHCPv4    string  `json:"dhcp_v4,omitempty"`
	VPNHint   string  `json:"vpn_hint,omitempty"`
	WiFi      *WiFi   `json:"wifi,omitempty"`
}

type WiFi struct {
	SSID         string `json:"ssid,omitempty"`
	BSSID        string `json:"bssid,omitempty"`
	Signal       string `json:"signal,omitempty"`
	Channel      int    `json:"channel,omitempty"`
	FrequencyMHz int    `json:"frequency_mhz,omitempty"`
}

type Firewall struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

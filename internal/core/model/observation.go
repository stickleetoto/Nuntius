package model

import "time"

const (
	ObservationFormat  = "nuntius.observation"
	ObservationVersion = 1
)

type DetailLevel string

const (
	DetailBasic    DetailLevel = "basic"
	DetailExtended DetailLevel = "extended"
)

type LinkKind string

const (
	LinkEthernet LinkKind = "ethernet"
	LinkWiFi     LinkKind = "wifi"
	LinkTunnel   LinkKind = "tunnel"
	LinkLoopback LinkKind = "loopback"
	LinkVirtual  LinkKind = "virtual"
	LinkOther    LinkKind = "other"
)

type Presence string

const (
	Present         Presence = "present"
	Absent          Presence = "absent"
	PresenceUnknown Presence = "unknown"
)

type DNSStatus string

const (
	DNSConfigured DNSStatus = "configured"
	DNSNone       DNSStatus = "none"
	DNSUnknown    DNSStatus = "unknown"
)

type MissingReason string

const (
	MissingCollectorFailed MissingReason = "collector_failed"
	MissingNotReported     MissingReason = "not_reported"
	MissingUnresolved      MissingReason = "unresolved"
	// MissingTruncated means the list was longer than the format allows.
	MissingTruncated MissingReason = "truncated"
)

// Observation is the exchange format between devices. The basic level holds no
// addresses, hardware IDs, host names, interface names or process names.
type Observation struct {
	Format      string            `json:"format"`
	Version     int               `json:"schema_version"`
	ID          string            `json:"observation_id"`
	NodeID      string            `json:"node_id"`
	ObservedAt  time.Time         `json:"observed_at"`
	ToolVersion string            `json:"tool_version"`
	Source      ObservationSource `json:"source"`
	Detail      DetailLevel       `json:"detail"`
	Links       []ObservedLink    `json:"links"`
	Routes      ObservedRoutes    `json:"routes"`
	DNS         ObservedDNS       `json:"dns"`
	Missing     []MissingField    `json:"missing"`
	Extended    *ExtendedDetail   `json:"extended,omitempty"`
}

type ObservationSource struct {
	OS   string `json:"os"`
	Arch string `json:"arch"`
}

// ObservedLink uses a generated reference such as "ethernet-1" because real
// interface names can embed a MAC address or a personal label. MTU is 0 when
// the platform reports no limit, as Windows does for loopback.
type ObservedLink struct {
	Ref  string   `json:"ref"`
	Kind LinkKind `json:"kind"`
	Up   bool     `json:"up"`
	MTU  int      `json:"mtu"`
}

type ObservedRoutes struct {
	IPv4 DefaultRoute `json:"ipv4"`
	IPv6 DefaultRoute `json:"ipv6"`
}

type DefaultRoute struct {
	Default Presence `json:"default"`
	LinkRef string   `json:"link,omitempty"`
}

type ObservedDNS struct {
	Status      DNSStatus `json:"status"`
	ServerCount int       `json:"server_count"`
}

type MissingField struct {
	Field  string        `json:"field"`
	Reason MissingReason `json:"reason"`
}

// ExtendedDetail is only filled after the user confirms an extended export.
type ExtendedDetail struct {
	Hostname   string         `json:"hostname,omitempty"`
	Links      []ExtendedLink `json:"links,omitempty"`
	Gateways   []string       `json:"default_gateways,omitempty"`
	DNSServers []string       `json:"dns_servers,omitempty"`
}

type ExtendedLink struct {
	Ref       string   `json:"ref"`
	Name      string   `json:"name"`
	Addresses []string `json:"addresses,omitempty"`
}

// ObservationKey identifies a stored observation without reading its contents.
type ObservationKey struct {
	ID         string
	ObservedAt time.Time
}

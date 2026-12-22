package model

import "time"

// Measurement is the part of a CheckReport that a device sends to its hub. It
// names the approved target, but no resolved, router or resolver address.
type Measurement struct {
	Version    int             `json:"schema_version"`
	ID         string          `json:"measurement_id"`
	NodeID     string          `json:"node_id"`
	Target     string          `json:"target"`
	Host       string          `json:"host"`
	Family     AddressFamily   `json:"family,omitempty"`
	MeasuredAt time.Time       `json:"measured_at"`
	Checks     []MeasuredCheck `json:"checks"`
}

type MeasuredCheck struct {
	Check  string         `json:"check"`
	Status CheckStatus    `json:"status"`
	Reason string         `json:"reason,omitempty"`
	DNS    []MeasuredDNS  `json:"dns,omitempty"`
	TCPMS  *float64       `json:"tcp_ms,omitempty"`
	Ping   *MeasuredPing  `json:"ping,omitempty"`
	Trace  *MeasuredTrace `json:"trace,omitempty"`
}

// MeasuredDNS is one query. Source tells a system resolver from an approved one.
type MeasuredDNS struct {
	Source     string        `json:"source"`
	Type       DNSRecordType `json:"type"`
	Outcome    DNSOutcome    `json:"outcome"`
	DurationMS float64       `json:"duration_ms"`
}

type MeasuredPing struct {
	RTTMS []float64 `json:"rtt_ms"`
	Lost  int       `json:"lost"`
}

// MeasuredTrace counts hops. A silent hop is not a broken connection.
type MeasuredTrace struct {
	Hops    int  `json:"hops"`
	Silent  int  `json:"silent_hops"`
	Reached bool `json:"reached"`
}

// ClockEstimate is how far the clock of a device runs ahead of its hub.
type ClockEstimate struct {
	OffsetMS float64 `json:"offset_ms"`
	ErrorMS  float64 `json:"error_ms"`
}

// HubMeasurement is a stored measurement with the hub's view of its arrival.
type HubMeasurement struct {
	ReceivedAt time.Time `json:"received_at"`
	// Clock is nil when the offset was unknown at delivery.
	Clock       *ClockEstimate `json:"clock,omitempty"`
	Measurement Measurement    `json:"measurement"`
}

// SeriesDifferentHosts means that both devices use one target name for
// different hosts.
const SeriesDifferentHosts = "different_hosts"

// DeviceMetric compares one kind of measurement, such as "ping", "dns:A" for
// the system resolvers or "dns:A (approved)" for approved ones. Ping and TCP
// name the address family, as in "ping (ipv6)", when the results have both.
type DeviceMetric struct {
	Metric string `json:"metric"`
	SeriesComparison
}

type DeviceTargetSide struct {
	NodeID       string `json:"node_id"`
	Alias        string `json:"alias"`
	Measurements int    `json:"measurements"`
	// Outcomes counts results per check, for example "dns: pass".
	Outcomes map[string]int `json:"outcomes"`
	// Trace is the newest route summary.
	Trace *MeasuredTrace `json:"trace,omitempty"`
}

// TargetComparison compares how two devices reach the same approved target.
type TargetComparison struct {
	Target     string           `json:"target"`
	Host       string           `json:"host,omitempty"`
	Since      time.Time        `json:"since"`
	Comparable bool             `json:"comparable"`
	Reason     string           `json:"reason,omitempty"`
	A          DeviceTargetSide `json:"a"`
	B          DeviceTargetSide `json:"b"`
	Metrics    []DeviceMetric   `json:"metrics"`
}

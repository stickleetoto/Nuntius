package model

import "time"

// Incident is one problem with one target of one device, from the first bad
// measurement to its recovery.
type Incident struct {
	ID       string `json:"incident_id"`
	Rule     string `json:"rule"`
	Severity string `json:"severity"`
	NodeID   string `json:"node_id"`
	Target   string `json:"target"`
	Family   string `json:"family,omitempty"`
	Unit     string `json:"unit"`
	// OpenedAt is the first bad measurement, DetectedAt the one that met the
	// condition of the rule, LastBadAt the latest.
	OpenedAt   time.Time `json:"opened_at"`
	DetectedAt time.Time `json:"detected_at"`
	LastBadAt  time.Time `json:"last_bad_at"`
	// Bad counts bad measurements.
	Bad   int     `json:"bad_measurements"`
	Last  float64 `json:"last_value"`
	Worst float64 `json:"worst_value"`
	// NoDataSince is set while the device is silent. The incident then stays
	// open, because nothing is known about its recovery.
	NoDataSince *time.Time `json:"no_data_since,omitempty"`

	AcknowledgedAt *time.Time `json:"acknowledged_at,omitempty"`
	AcknowledgedBy string     `json:"acknowledged_by,omitempty"`
	Note           string     `json:"note,omitempty"`

	ClosedAt    *time.Time  `json:"closed_at,omitempty"`
	CloseReason CloseReason `json:"close_reason,omitempty"`
}

type CloseReason string

const (
	CloseRecovered CloseReason = "recovered"
	// The other reasons say nothing about the network.
	CloseRuleRemoved   CloseReason = "rule_removed"
	CloseRuleChanged   CloseReason = "rule_changed"
	CloseDeviceRemoved CloseReason = "device_removed"
)

type AlertEventType string

const (
	EventOpened       AlertEventType = "opened"
	EventClosed       AlertEventType = "closed"
	EventNoData       AlertEventType = "no_data"
	EventDataResumed  AlertEventType = "data_resumed"
	EventAcknowledged AlertEventType = "acknowledged"
	// EventWindowEnded sums up what is still open after a maintenance window.
	EventWindowEnded AlertEventType = "maintenance_ended"
)

// AlertEvent is one entry of the permanent record of decisions.
type AlertEvent struct {
	ID   string         `json:"event_id"`
	Type AlertEventType `json:"type"`
	// At is the device time of the measurement behind the event.
	At time.Time `json:"at"`
	// RecordedAt is the hub time of the decision.
	RecordedAt time.Time `json:"recorded_at"`
	Rule       string    `json:"rule,omitempty"`
	NodeID     string    `json:"node_id,omitempty"`
	Target     string    `json:"target,omitempty"`
	Family     string    `json:"family,omitempty"`
	Incident   *Incident `json:"incident,omitempty"`
	// Window is the maintenance window that kept the event from being delivered,
	// or the one that ended.
	Window string     `json:"window,omitempty"`
	Open   []Incident `json:"open,omitempty"`
}

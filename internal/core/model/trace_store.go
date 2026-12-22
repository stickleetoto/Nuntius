package model

import "time"

// SavedTrace is a stored route measurement. The trace itself holds the
// requested name, the measured address, its family, the tool and its settings.
type SavedTrace struct {
	Version int       `json:"schema_version"`
	ID      string    `json:"trace_id"`
	Name    string    `json:"name,omitempty"`
	SavedAt time.Time `json:"saved_at"`
	// NodeID is the device that measured, when it has a registered identity.
	NodeID string      `json:"node_id,omitempty"`
	Trace  TraceResult `json:"trace"`
}

// TraceSummary is a saved trace without its hops.
type TraceSummary struct {
	ID         string        `json:"trace_id"`
	Name       string        `json:"name,omitempty"`
	NodeID     string        `json:"node_id,omitempty"`
	StartedAt  time.Time     `json:"started_at"`
	Target     string        `json:"target"`
	ResolvedIP string        `json:"resolved_ip"`
	Family     AddressFamily `json:"family"`
	Method     string        `json:"method,omitempty"`
	Tool       string        `json:"tool,omitempty"`
	Protocol   string        `json:"protocol,omitempty"`
	Reached    bool          `json:"reached"`
	HopCount   int           `json:"hop_count"`
}

type TraceDiff struct {
	From               TraceSummary `json:"from"`
	To                 TraceSummary `json:"to"`
	DestinationChanged bool         `json:"destination_changed"`
	TraceComparison
	// Notes explain what limits the comparison.
	Notes []string `json:"notes"`
}

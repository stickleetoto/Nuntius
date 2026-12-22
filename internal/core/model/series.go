package model

import "time"

// SeriesPoint is one measurement. A nil RTT is a probe without a reply.
type SeriesPoint struct {
	At    time.Time `json:"at"`
	RTTMS *float64  `json:"rtt_ms,omitempty"`
}

// DeviceSeries holds the measurements of one device, stamped by its own clock.
type DeviceSeries struct {
	NodeID string        `json:"node_id"`
	Points []SeriesPoint `json:"points"`
	// ClockOffset is how far this device's clock runs ahead of the common
	// reference, for example the hub. ClockError is the uncertainty of that value
	// in both directions; nil means that the offset was never measured.
	ClockOffset time.Duration  `json:"clock_offset_ns"`
	ClockError  *time.Duration `json:"clock_error_ns,omitempty"`
}

// Reasons why two series have no comparison.
const (
	SeriesInvalid       = "invalid_measurement"
	SeriesNoData        = "no_measurements"
	SeriesClockUnknown  = "clock_offset_unknown"
	SeriesNoOverlap     = "no_common_time"
	SeriesTooFewSamples = "too_few_samples_in_common_time"
)

type SeriesSide struct {
	NodeID string       `json:"node_id"`
	Used   int          `json:"measurements_used"`
	Stats  QualityStats `json:"stats"`
}

// SeriesDifference is B minus A.
type SeriesDifference struct {
	// MedianMS is null when one device lost nearly all probes.
	MedianMS    *float64 `json:"median_ms"`
	LossPercent float64  `json:"loss_percent_points"`
	// Lower is the node ID with the lower median, or empty when they are equal.
	Lower string `json:"lower_median_node_id,omitempty"`
}

// SeriesComparison has a Difference only when both devices measured often
// enough in the same period. Otherwise Reason says why not.
type SeriesComparison struct {
	Comparable bool              `json:"comparable"`
	Reason     string            `json:"reason,omitempty"`
	From       *time.Time        `json:"common_from,omitempty"`
	To         *time.Time        `json:"common_to,omitempty"`
	ClockError time.Duration     `json:"clock_error_ns"`
	A          SeriesSide        `json:"a"`
	B          SeriesSide        `json:"b"`
	Difference *SeriesDifference `json:"difference,omitempty"`
}

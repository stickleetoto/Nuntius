package model

import "time"

// Series identifies what was measured. The unit is part of the identity, so
// values with different units can never be mixed.
type Series struct {
	NodeID string `json:"node_id"`
	// Target is the name of a registered profile, not an address.
	Target string `json:"target"`
	Family string `json:"family,omitempty"`
	Metric string `json:"metric"`
	Unit   string `json:"unit"`
}

// Measurement is the outcome of one check. Failures stay visible: they count
// as attempts without a value and are never written as zero.
type Measurement struct {
	ID string `json:"measurement_id"`
	Series
	At time.Time `json:"at"`
	// IntervalSeconds is the planned time to the next measurement. Without it
	// a gap cannot be recognized.
	IntervalSeconds int            `json:"interval_seconds"`
	Attempts        int            `json:"attempts"`
	Values          []float64      `json:"values"`
	Failures        map[string]int `json:"failures,omitempty"`
}

// Hourly summarizes one series in one UTC hour. Rates use the original counts,
// so hours can be added up without averaging averages.
type Hourly struct {
	Series
	Hour         time.Time      `json:"hour"`
	Measurements int            `json:"measurements"`
	Attempts     int            `json:"attempts"`
	Successes    int            `json:"successes"`
	Sum          float64        `json:"sum"`
	Min          *float64       `json:"min,omitempty"`
	Max          *float64       `json:"max,omitempty"`
	Failures     map[string]int `json:"failures,omitempty"`
	// Histogram counts values per bucket. See history.Bucket.
	Histogram map[int]int `json:"histogram,omitempty"`
	// MissingSeconds is the part of the hour without a planned measurement.
	MissingSeconds int `json:"missing_seconds"`
}

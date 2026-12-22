package model

import "time"

type ComparisonStatus string

const (
	ComparisonSame      ComparisonStatus = "same"
	ComparisonDifferent ComparisonStatus = "different"
	// ComparisonUnknown means at least one side has no value. It is not a difference.
	ComparisonUnknown ComparisonStatus = "unknown"
)

type ComparisonItem struct {
	Field  string           `json:"field"`
	Status ComparisonStatus `json:"status"`
	A      string           `json:"a,omitempty"`
	B      string           `json:"b,omitempty"`
}

type ComparisonSide struct {
	NodeID        string         `json:"node_id"`
	Alias         string         `json:"alias"`
	ObservationID string         `json:"observation_id"`
	ObservedAt    time.Time      `json:"observed_at"`
	Missing       []MissingField `json:"missing"`
}

type ComparisonWarning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type NodeComparison struct {
	Version     int                 `json:"schema_version"`
	ID          string              `json:"comparison_id"`
	CreatedAt   time.Time           `json:"created_at"`
	A           ComparisonSide      `json:"a"`
	B           ComparisonSide      `json:"b"`
	SkewSeconds float64             `json:"skew_seconds"`
	MaxSkew     float64             `json:"max_skew_seconds"`
	Items       []ComparisonItem    `json:"items"`
	Warnings    []ComparisonWarning `json:"warnings"`
}

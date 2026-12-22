// Package hubapi defines the messages between devices and a hub. Only devices
// open connections, and no message asks a device to do anything.
package hubapi

import (
	"encoding/json"
	"time"

	"nuntius/internal/core/model"
)

const (
	Protocol = 1

	PathEnroll = "/v1/enroll"
	PathReport = "/v1/reports"
	PathRenew  = "/v1/renew"

	MaxBatch       = 20
	MaxReportBytes = 1 << 20
	MaxEnrollBytes = 16 << 10

	MinInterval     = 30 * time.Second
	MaxInterval     = 24 * time.Hour
	DefaultInterval = 5 * time.Minute
)

type EnrollRequest struct {
	Protocol    int    `json:"protocol"`
	Code        string `json:"code"`
	NodeID      string `json:"node_id"`
	OS          string `json:"os"`
	Arch        string `json:"arch"`
	ToolVersion string `json:"tool_version"`
	Request     []byte `json:"certificate_request"`
}

type EnrollResponse struct {
	Protocol    int    `json:"protocol"`
	Certificate string `json:"certificate_pem"`
	Authority   string `json:"authority_pem"`
	ReportPort  int    `json:"report_port"`
	Alias       string `json:"alias"`
}

type RenewRequest struct {
	Protocol int    `json:"protocol"`
	Request  []byte `json:"certificate_request"`
}

type RenewResponse struct {
	Protocol    int    `json:"protocol"`
	Certificate string `json:"certificate_pem"`
}

type ReportRequest struct {
	Protocol        int               `json:"protocol"`
	SentAt          time.Time         `json:"sent_at"`
	IntervalSeconds int               `json:"interval_seconds"`
	Observations    []json.RawMessage `json:"observations"`
	// Measurements are results of approved targets. Hubs before v0.8 ignore them.
	Measurements []json.RawMessage `json:"measurements,omitempty"`
	// Clock is absent until the device completed one exchange with this hub.
	Clock *model.ClockEstimate `json:"clock,omitempty"`
}

type ResultStatus string

const (
	Stored    ResultStatus = "stored"
	Duplicate ResultStatus = "duplicate"
	// Rejected is final. Sending the same observation again cannot succeed.
	Rejected ResultStatus = "rejected"
)

// ReportResponse has one result per observation and per measurement, in request
// order.
type ReportResponse struct {
	Protocol   int            `json:"protocol"`
	ReceivedAt time.Time      `json:"received_at"`
	Results    []ReportResult `json:"results"`
	// MeasurementResults is absent in answers of hubs before v0.8.
	MeasurementResults []ReportResult `json:"measurement_results,omitempty"`
}

type ReportResult struct {
	Status ResultStatus `json:"status"`
	Reason string       `json:"reason,omitempty"`
}

// Error codes tell a device whether retrying can help. It retries after every
// code that it does not know.
const (
	CodeInvalid     = "invalid_request"
	CodeProtocol    = "unsupported_protocol"
	CodeRefused     = "enrollment_refused"
	CodeRevoked     = "revoked"
	CodeUnknownNode = "not_enrolled"
	CodeLimited     = "rate_limited"
	CodeIncomplete  = "incomplete_request"
	CodeExpired     = "certificate_expired"
	CodeUnavailable = "unavailable"
)

type ErrorResponse struct {
	Protocol int    `json:"protocol"`
	Code     string `json:"code"`
	Message  string `json:"message"`
}
